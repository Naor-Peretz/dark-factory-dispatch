package engine

import "testing"

func TestSplit(t *testing.T) {
	for _, c := range []struct{ price, pay, r, cr, p int }{
		{8400, 100, 5880, 700, 1820},
		{8400, 260, 5880, 860, 1660},
		{1000, 3990, 700, 300, 0},
		{7001, 100, 4900, 700, 1401},
		{1290, 100, 903, 387, 0},
		{1370, 100, 959, 411, 0},
		{1001, 100, 700, 301, 0},
		{100000, 7980, 70000, 8580, 21420},
	} {
		r, cr, p := Split(c.price, c.pay)
		if r != c.r || cr != c.cr || p != c.p || r+cr+p != c.price {
			t.Errorf("Split(%d, %d) = %d %d %d, want %d %d %d", c.price, c.pay, r, cr, p, c.r, c.cr, c.p)
		}
	}
}

func TestValue(t *testing.T) {
	for _, c := range []struct{ price, late, want int }{
		{8400, -5, 8400}, {8400, 0, 8400}, {8400, 600, 5600}, {5800, 600, 3866},
		{8400, 1800, 0}, {8400, 1801, -4200}, {7001, 2300, -3500},
	} {
		if got := Value(c.price, c.late); got != c.want {
			t.Errorf("Value(%d, %d) = %d, want %d", c.price, c.late, got, c.want)
		}
	}
}

func town(caps ...int) *Engine {
	e := New(NewSmart())
	cfg := Config{OpsToken: "ops"}
	cfg.Restaurants = []RestCfg{{"r1", Loc{100, 100}, 600}, {"r2", Loc{130, 100}, 300}}
	for i, c := range caps {
		cfg.Couriers = append(cfg.Couriers, CourierCfg{string(rune('a' + i)), Loc{90 - 10*i, 100}, string(rune('A' + i)), c})
	}
	cfg.Customers = []CustomerCfg{{"u1", "t"}}
	e.Reset(cfg, 1)
	return e
}

func TestSingleOrderPaysStageOneTravel(t *testing.T) {
	e := town(1)
	o, out, ok := e.Place("u1", e.Rests["r1"], Loc{110, 100}, 8400, 0)
	if !ok || len(out.Pairs) != 1 {
		t.Fatalf("order not dispatched at once: ok=%v pairs=%d", ok, len(out.Pairs))
	}
	c := e.Couriers[0]
	if len(c.Route) != 2 || !c.OnWay || c.LeftAt != 0 {
		t.Fatalf("route %v onway %v left %d", len(c.Route), c.OnWay, c.LeftAt)
	}
	if code, _ := e.Report(c, "picked_up", o.ID, o.ReadyAt); code != "" {
		t.Fatal(code)
	}
	if code, _ := e.Report(c, "delivered", o.ID, o.ReadyAt+200); code != "" {
		t.Fatal(code)
	}
	l := e.Ledger[0]
	if l.Restaurant != 5880 || l.CourierPay != 700 || l.Platform != 1820 {
		t.Fatalf("split %d %d %d, want 5880 700 1820 (stage 1's 10 x blocks)", l.Restaurant, l.CourierPay, l.Platform)
	}
}

func TestSharedTravel(t *testing.T) {
	e := town(2)
	a, _, _ := e.Place("u1", e.Rests["r1"], Loc{110, 100}, 8400, 0)
	b, _, _ := e.Place("u1", e.Rests["r1"], Loc{120, 100}, 8400, 0)
	c := e.Couriers[0]
	if len(c.Held) != 2 {
		t.Fatalf("held %d, want 2", len(c.Held))
	}
	ready := a.ReadyAt
	// pickup a, pickup b, dropoff a, dropoff b (the plan's order for same-restaurant orders)
	for _, step := range []struct {
		ev string
		o  *Order
	}{{"picked_up", a}, {"picked_up", b}} {
		if code, _ := e.Report(c, step.ev, step.o.ID, ready); code != "" {
			t.Fatalf("%s %s: %s", step.ev, step.o.ID, code)
		}
	}
	first := c.Route[0].O
	second := c.Route[1].O
	if code, _ := e.Report(c, "delivered", first.ID, ready+200); code != "" {
		t.Fatal(code)
	}
	if code, _ := e.Report(c, "delivered", second.ID, ready+400); code != "" {
		t.Fatal(code)
	}
	// leg restaurant -> first drop: 2 on board, blocks 10 or 20; then first -> second: 1 on board
	if a.Pay+b.Pay != 10*Dist(Loc{100, 100}, first.Drop)+10*Dist(first.Drop, second.Drop) {
		t.Fatalf("pay %d + %d does not add up to the legs travelled", a.Pay, b.Pay)
	}
}

func TestReportRefusalOrder(t *testing.T) {
	e := town(2)
	a, _, _ := e.Place("u1", e.Rests["r1"], Loc{110, 100}, 8400, 0)
	c := e.Couriers[0]
	if code, _ := e.Report(c, "picked_up", "nope", 700); code != ErrWrongOrder {
		t.Fatalf("unknown order: %q", code)
	}
	if code, _ := e.Report(c, "delivered", a.ID, 700); code != ErrWrongState {
		t.Fatalf("dropoff before pickup: %q", code)
	}
	if code, _ := e.Report(c, "picked_up", a.ID, a.ReadyAt-1); code != ErrNotReady {
		t.Fatalf("early pickup: %q", code)
	}
}

// TestDayInvariants plays a small day and checks the spec invariants after every request.
func TestDayInvariants(t *testing.T) {
	for _, cp := range []int{1, 2, 3, 4} {
		e := town(cp, cp, cp)
		check := func(at int, out Outcome) {
			seenC, seenO := map[*Courier]bool{}, map[*Order]bool{}
			for _, p := range out.Pairs {
				if seenO[p.Order] {
					t.Fatalf("cap %d at %d: an order named twice", cp, at)
				}
				seenO[p.Order] = true
			}
			for _, ru := range out.Routes {
				if seenC[ru.Courier] {
					t.Fatalf("cap %d at %d: a courier named twice in routes", cp, at)
				}
				seenC[ru.Courier] = true
			}
			for _, c := range e.Couriers {
				if len(c.Held) > c.Cap {
					t.Fatalf("cap %d at %d: courier %s holds %d", cp, at, c.ID, len(c.Held))
				}
				if !validRoute(c, c.Route) {
					t.Fatalf("cap %d at %d: courier %s has an invalid route", cp, at, c.ID)
				}
				if len(c.Route) > 0 && (!c.OnWay) {
					t.Fatalf("cap %d at %d: courier %s has a route but is not on its way", cp, at, c.ID)
				}
			}
			for _, o := range e.WaitingOrders() {
				if o.PromisedBy < at {
					for _, c := range e.Couriers {
						if len(c.Held) == 0 {
							t.Fatalf("cap %d at %d: courier idle while order %s is past its promise", cp, at, o.ID)
						}
					}
				}
			}
		}
		now := 0
		for i := 0; i < 60; i++ {
			now += 37
			r := e.Rests["r1"]
			if i%3 == 0 {
				r = e.Rests["r2"]
			}
			_, out, _ := e.Place("u1", r, Loc{100 + i, 120 - i}, 3000+100*i, now)
			check(now, out)
			e.MaxAt = now
			for _, c := range e.Couriers {
				if len(c.Route) == 0 || !c.OnWay {
					continue
				}
				st := c.Route[0]
				arr := c.LeftAt + Travel(c.Loc, st.Loc())
				if st.Pickup && arr < st.O.ReadyAt {
					arr = st.O.ReadyAt
				}
				if arr > now {
					continue
				}
				ev := "delivered"
				if st.Pickup {
					ev = "picked_up"
				}
				code, out := e.Report(c, ev, st.O.ID, now)
				if code != "" {
					t.Fatalf("cap %d: %s refused: %s", cp, ev, code)
				}
				check(now, out)
			}
			check(now, e.Tick(now))
		}
		if len(e.Ledger) == 0 {
			t.Fatalf("cap %d: nothing was delivered", cp)
		}
		for _, l := range e.Ledger {
			if l.Restaurant+l.CourierPay+l.Platform != l.Order.Price {
				t.Fatalf("split of %s does not sum to the price", l.Order.ID)
			}
		}
	}
}
