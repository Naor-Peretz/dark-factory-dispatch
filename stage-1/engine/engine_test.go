package engine

import "testing"

func TestSplit(t *testing.T) {
	for _, c := range []struct{ price, blocks, r, cr, p int }{
		{8400, 10, 5880, 700, 1820}, // spec §9 shape
		{8400, 26, 5880, 860, 1660}, // the spec's ledger example
		{1000, 400, 700, 300, 0},    // courier share capped at price - restaurant
		{7001, 10, 4900, 700, 1401}, // floor(price*70/100)
		{100000, 798, 70000, 8580, 21420},
		{1290, 10, 903, 387, 0}, // float 1290*0.7 truncates to 902
		{1370, 10, 959, 411, 0}, // float 1370*0.7 truncates to 958
		{1001, 10, 700, 301, 0}, // the second term of min() binds
	} {
		r, cr, p := Split(c.price, c.blocks)
		if r != c.r || cr != c.cr || p != c.p || r+cr+p != c.price {
			t.Errorf("Split(%d, %d) = %d %d %d, want %d %d %d", c.price, c.blocks, r, cr, p, c.r, c.cr, c.p)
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

// TestDayInvariants plays a small day against the policy and checks the spec §1 invariants
// after every request.
func TestDayInvariants(t *testing.T) {
	e := New(NewSmart())
	cfg := Config{OpsToken: "ops"}
	cfg.Restaurants = []RestCfg{{"r1", Loc{100, 100}, 600}, {"r2", Loc{130, 100}, 300}}
	for i := 0; i < 3; i++ {
		cfg.Couriers = append(cfg.Couriers, CourierCfg{string(rune('a' + i)), Loc{90 - 10*i, 100}, string(rune('A' + i))})
	}
	cfg.Customers = []CustomerCfg{{"u1", "t"}}
	e.Reset(cfg, 1)
	check := func(at int, pairs []Pair) {
		seenC, seenO := map[*Courier]bool{}, map[*Order]bool{}
		for _, p := range pairs {
			if seenC[p.Courier] || seenO[p.Order] {
				t.Fatalf("at %d: a response names a courier or an order twice", at)
			}
			seenC[p.Courier], seenO[p.Order] = true, true
			if p.Order.Courier != p.Courier || p.Courier.Order != p.Order {
				t.Fatalf("at %d: dispatch not applied", at)
			}
		}
		idle := 0
		for _, c := range e.Couriers {
			if c.Order == nil {
				idle++
			}
		}
		for _, o := range e.WaitingOrders() {
			if o.PromisedBy < at && idle > 0 {
				t.Fatalf("at %d: courier idle while order %s is past its promise", at, o.ID)
			}
		}
	}
	now := 0
	for i := 0; i < 40; i++ {
		now += 37
		r := e.Rests["r1"]
		if i%3 == 0 {
			r = e.Rests["r2"]
		}
		_, pairs, _ := e.Place("u1", r, Loc{100 + i, 120 - i}, 3000+100*i, now)
		check(now, pairs)
		e.MaxAt = now
		// deliver whatever the couriers carry, as soon as it is possible
		for _, c := range e.Couriers {
			if o := c.Order; o != nil && o.Status == Dispatched && now >= o.ReadyAt {
				code, pairs := e.Report(c, "picked_up", o.ID, now)
				if code != "" {
					t.Fatalf("picked_up refused: %s", code)
				}
				check(now, pairs)
			} else if o != nil && o.Status == PickedUp && now >= o.PickedUp+Travel(o.Rest.Loc, o.Drop) {
				code, pairs := e.Report(c, "delivered", o.ID, now)
				if code != "" {
					t.Fatalf("delivered refused: %s", code)
				}
				check(now, pairs)
			}
		}
		check(now, e.Tick(now))
	}
	if len(e.Ledger) == 0 {
		t.Fatal("nothing was delivered")
	}
	for _, l := range e.Ledger {
		if l.Restaurant+l.CourierPay+l.Platform != l.Order.Price {
			t.Fatalf("split of %s does not sum to the price", l.Order.ID)
		}
	}
}
