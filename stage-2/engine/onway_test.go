package engine

import "testing"

// swapper wraps the shipped policy and, whatever it would have decided, proposes for every
// courier a valid route that starts with a different stop (the first single stop that can be
// moved to the front): the temptation the on-its-way rule has to resist.
type swapper struct{ *Smart }

func (s swapper) Decide(now int, own *Courier) ([]Pair, []RouteUpdate) {
	pairs, _ := s.Smart.Decide(now, own)
	var out []RouteUpdate
	for _, c := range s.e.Couriers {
		for k := 1; k < len(c.Route); k++ {
			st := append([]Stop{c.Route[k]}, c.Route[:k]...)
			st = append(st, c.Route[k+1:]...)
			if validRoute(c, st) {
				out = append(out, RouteUpdate{c, st})
				break
			}
		}
	}
	return pairs, out
}

func twoOrders(e *Engine) (*Order, *Order) {
	a, _, _ := e.Place("u1", e.Rests["r1"], Loc{110, 100}, 8400, 0)
	b, _, _ := e.Place("u1", e.Rests["r1"], Loc{120, 100}, 8400, 0)
	return a, b
}

// A courier on its way keeps its next stop: a route that changes it is dropped, unless the
// courier is the one whose report is being answered.
func TestOnWayCourierKeepsNextStop(t *testing.T) {
	e := New(swapper{NewSmart()})
	cfg := Config{OpsToken: "ops", Restaurants: []RestCfg{{"r1", Loc{100, 100}, 600}},
		Couriers: []CourierCfg{{"a", Loc{90, 100}, "A", 2}}, Customers: []CustomerCfg{{"u1", "t"}}}
	e.Reset(cfg, 1)
	a, b := twoOrders(e)
	c := e.Couriers[0]
	if !c.OnWay || len(c.Route) != 4 || c.Route[0].O != a || !c.Route[0].Pickup {
		t.Fatalf("setup: onway %v route %d", c.OnWay, len(c.Route))
	}
	before := append([]Stop(nil), c.Route...)
	e.MaxAt = 5
	out := e.Tick(5)
	if len(out.Routes) != 0 || !sameStops(c.Route, before) {
		t.Fatalf("a tick changed an on-its-way courier's first stop (%d routes)", len(out.Routes))
	}
	// the courier reports its own pickup: now its route may be rearranged (first stop swapped)
	e.MaxAt = a.ReadyAt
	rest := append([]Stop(nil), c.Route[1:]...)
	code, out := e.Report(c, "picked_up", a.ID, a.ReadyAt)
	if code != "" {
		t.Fatal(code)
	}
	if len(out.Routes) != 1 || out.Routes[0].Courier != c {
		t.Fatalf("own report: %d routes, want 1 for the reporting courier", len(out.Routes))
	}
	if len(c.Route) != len(rest) || c.Route[0] == rest[0] {
		t.Fatalf("the reporting courier's first stop was not rearranged")
	}
	_ = b
}

// The exception in use, with the shipped policy: capacity 2, one courier, a third order
// waiting. After the courier reports its first pickup the policy re-sequences what is left so
// that the first order is delivered before the second is collected.
func TestOwnReportReordersRoute(t *testing.T) {
	e := New(NewSmart())
	cfg := Config{OpsToken: "ops",
		Restaurants: []RestCfg{{"r1", Loc{100, 100}, 600}, {"r2", Loc{130, 100}, 300}},
		Couriers:    []CourierCfg{{"a", Loc{90, 100}, "A", 2}}, Customers: []CustomerCfg{{"u1", "t"}}}
	e.Reset(cfg, 1)
	for _, p := range []struct {
		r  string
		d  Loc
		at int
	}{{"r1", Loc{104, 111}, 0}, {"r2", Loc{131, 106}, 60}, {"r1", Loc{107, 87}, 98}} {
		e.MaxAt = p.at
		e.Place("u1", e.Rests[p.r], p.d, 6000, p.at)
	}
	c := e.Couriers[0]
	old := append([]Stop(nil), c.Route...)
	if len(old) != 4 || !old[0].Pickup || !old[1].Pickup || old[2].Pickup || old[3].Pickup {
		t.Fatalf("setup: route %d stops", len(old))
	}
	st := old[0]
	now := 896
	e.MaxAt = now
	code, out := e.Report(c, "picked_up", st.O.ID, now)
	if code != "" {
		t.Fatal(code)
	}
	if len(out.Routes) != 1 || out.Routes[0].Courier != c {
		t.Fatalf("%d route updates, want one for the reporting courier", len(out.Routes))
	}
	rest := old[1:]
	if len(c.Route) != len(rest) || sameStops(c.Route, rest) {
		t.Fatalf("route was not reordered (%d stops)", len(c.Route))
	}
	if c.Route[0] == rest[0] {
		t.Fatalf("first stop did not change")
	}
	if !validRoute(c, c.Route) {
		t.Fatal("reordered route is not valid")
	}
}

// lazy never dispatches: only the engine's invariant-4 guard can send a courier.
type lazy struct{ *Smart }

func (l lazy) Decide(now int, own *Courier) ([]Pair, []RouteUpdate) { return nil, nil }

// The guard fires on the tick at which promised_by falls, not one tick later, and not before.
func TestInvariantFourFiresAtPromise(t *testing.T) {
	e := New(lazy{NewSmart()})
	cfg := Config{OpsToken: "ops", Restaurants: []RestCfg{{"r1", Loc{100, 100}, 600}},
		Couriers: []CourierCfg{{"a", Loc{90, 100}, "A", 1}}, Customers: []CustomerCfg{{"u1", "t"}}}
	e.Reset(cfg, 1)
	o, out, ok := e.Place("u1", e.Rests["r1"], Loc{110, 100}, 8400, 0)
	if !ok || len(out.Pairs) != 0 {
		t.Fatalf("setup: ok %v pairs %d", ok, len(out.Pairs))
	}
	e.MaxAt = o.PromisedBy - 1
	if out := e.Tick(o.PromisedBy - 1); len(out.Pairs) != 0 {
		t.Fatal("guard fired before the promise")
	}
	e.MaxAt = o.PromisedBy
	if out := e.Tick(o.PromisedBy); len(out.Pairs) != 1 {
		t.Fatalf("guard did not fire at promised_by (%d): %d dispatches", o.PromisedBy, len(out.Pairs))
	}
}
