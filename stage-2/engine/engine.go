// Package engine is the Dispatch state machine: restaurants, couriers holding orders and
// following routes, orders, the ledger and the dispatch policy. It is pure and
// single-threaded; the caller serialises access.
package engine

import (
	"fmt"
	"sort"
)

// Rules of the world (spec stage 1 §3, §6, §9; stage 2 shared travel).
const (
	SecPerBlock = 20
	Slack       = 900
	LateLimit   = 1800
	MaxCapacity = 4
)

// Loc is a map location.
type Loc struct {
	X int `json:"x"`
	Y int `json:"y"`
}

// Dist is the grid distance in blocks.
func Dist(a, b Loc) int {
	dx, dy := a.X-b.X, a.Y-b.Y
	if dx < 0 {
		dx = -dx
	}
	if dy < 0 {
		dy = -dy
	}
	return dx + dy
}

// Travel is travel_seconds(a, b).
func Travel(a, b Loc) int { return SecPerBlock * Dist(a, b) }

// Order statuses.
const (
	Placed = iota
	Dispatched
	PickedUp
	Delivered
)

// StatusName is the wire name of an order status.
func StatusName(s int) string {
	switch s {
	case Placed:
		return "placed"
	case Dispatched:
		return "dispatched"
	case PickedUp:
		return "picked_up"
	}
	return "delivered"
}

// Restaurant is a place orders are collected from.
type Restaurant struct {
	ID   string
	Loc  Loc
	Prep int
}

// Order is one accepted order.
type Order struct {
	ID         string
	Seq        int
	Customer   string
	Rest       *Restaurant
	Drop       Loc
	Price      int
	Status     int
	PlacedAt   int
	ReadyAt    int
	PromisedBy int
	Courier    *Courier
	Dispatched int // -1 when not set
	PickedUp   int
	DeliveredA int
	Pay        int // the order's share of the legs it travelled (agorot)
	PlanIdx    int // policy scratch: index of the courier whose plan holds the order, or -1
}

// Stop is one stop of a route: the pickup or the dropoff of an order.
type Stop struct {
	O      *Order
	Pickup bool
}

// Loc is where the stop is.
func (s Stop) Loc() Loc {
	if s.Pickup {
		return s.O.Rest.Loc
	}
	return s.O.Drop
}

// Action is the wire name of the stop's action.
func (s Stop) Action() string {
	if s.Pickup {
		return "pickup"
	}
	return "dropoff"
}

// Courier is a person who carries orders.
type Courier struct {
	Idx       int
	ID        string
	Token     string
	Seed      Loc
	Loc       Loc // where the courier was at its last report, or its seeded location
	Cap       int
	Held      []*Order // dispatched and not yet delivered, in dispatch order
	Route     []Stop   // the stops still to make
	OnWay     bool     // a response has left the courier with Route and it has not reported
	LeftAt    int      // when it left for Route[0] (valid while OnWay)
	Delivered int
	Plan      []Stop // policy scratch: the stops of Route and of orders planned for it
}

// Status of a courier: idle, to_pickup or to_dropoff, read from its first stop.
func (c *Courier) Status() string {
	switch {
	case len(c.Route) == 0:
		return "idle"
	case c.Route[0].Pickup:
		return "to_pickup"
	}
	return "to_dropoff"
}

// LedgerEntry is the split of one delivered order.
type LedgerEntry struct {
	Order      *Order
	Courier    *Courier
	Restaurant int
	CourierPay int
	Platform   int
}

// Split is the three-way split of §9, with the courier's part from the shared travel pay.
func Split(price, pay int) (restaurant, courier, platform int) {
	restaurant = price * 70 / 100
	courier = 600 + pay
	if rest := price - restaurant; courier > rest {
		courier = rest
	}
	platform = price - restaurant - courier
	return
}

// Value is spec §9's value of an accepted order with lateness late (delivered).
func Value(price, late int) int {
	if late <= 0 {
		return price
	}
	if late <= LateLimit {
		return price * (LateLimit - late) / LateLimit
	}
	return -(price / 2)
}

// Config is what a reset carries.
type Config struct {
	Restaurants []RestCfg
	Couriers    []CourierCfg
	Customers   []CustomerCfg
	OpsToken    string
}

// RestCfg configures a restaurant.
type RestCfg struct {
	ID   string
	Loc  Loc
	Prep int
}

// CourierCfg configures a courier. Cap is 1 to 4; zero means 1.
type CourierCfg struct {
	ID    string
	Loc   Loc
	Token string
	Cap   int
}

// CustomerCfg configures a customer.
type CustomerCfg struct {
	ID    string
	Token string
}

// Pair is one dispatch decision.
type Pair struct {
	Courier *Courier
	Order   *Order
}

// RouteUpdate replaces one courier's route.
type RouteUpdate struct {
	Courier *Courier
	Stops   []Stop
}

// Outcome is what a request's response carries.
type Outcome struct {
	Pairs  []Pair
	Routes []RouteUpdate
}

// Policy decides admissions, dispatches and routes.
type Policy interface {
	// Attach is called when all state was replaced or restored; it rebuilds plans.
	Attach(e *Engine, now int)
	// Admit decides whether to accept o (not yet registered). If it accepts, the policy
	// has recorded o in its own plans.
	Admit(o *Order, now int) bool
	// Decide returns the dispatches to issue at now and the routes that replace couriers'
	// routes after them. own is the courier whose report is being answered, if any: only its
	// route may be reordered freely, a courier already on its way keeps its next stop.
	Decide(now int, own *Courier) ([]Pair, []RouteUpdate)
	// Forget removes o from the policy's plans (the engine is dispatching it).
	Forget(o *Order)
	// Adopt records that the engine dispatched o to c.
	Adopt(c *Courier, o *Order)
	// Advance records that c reported the first stop of its route.
	Advance(c *Courier)
}

// Effect is one state change, journaled so state can be rebuilt without the policy.
type Effect struct {
	K       string `json:"k"` // o order, d dispatch, p picked up, v delivered, r route
	Order   string `json:"o,omitempty"`
	Courier string `json:"c,omitempty"`
	At      int    `json:"at,omitempty"`
	// route: "p<order id>" or "d<order id>" per stop
	Stops []string `json:"s,omitempty"`
	// order creation
	Seq        int    `json:"seq,omitempty"`
	Customer   string `json:"u,omitempty"`
	Rest       string `json:"r,omitempty"`
	X          int    `json:"x,omitempty"`
	Y          int    `json:"y,omitempty"`
	Price      int    `json:"p,omitempty"`
	PlacedAt   int    `json:"pa,omitempty"`
	ReadyAt    int    `json:"ra,omitempty"`
	PromisedBy int    `json:"pb,omitempty"`
}

// Engine is the whole service state.
type Engine struct {
	Cfg         Config
	Rests       map[string]*Restaurant
	Couriers    []*Courier // sorted by courier id
	CourierByID map[string]*Courier
	Orders      []*Order // creation order == (placed_at, order_id) order
	OrderByID   map[string]*Order
	OrderPos    map[string]int
	Ledger      []*LedgerEntry
	LedgerPos   map[string]int
	MaxAt       int
	Gen         int
	Policy      Policy

	waiting map[*Order]struct{} // accepted, undispatched
	nextSeq int
	fx      []Effect

	// running totals over the ledger
	TotRestaurant, TotCourier, TotPlatform int
	valueDelivered                         int
	undelivered                            map[*Order]struct{}
}

// New returns an empty engine using pol.
func New(pol Policy) *Engine {
	e := &Engine{Policy: pol}
	e.Reset(Config{}, 0)
	return e
}

// Reset replaces all state.
func (e *Engine) Reset(cfg Config, gen int) {
	e.Cfg = cfg
	e.Gen = gen
	e.Rests = make(map[string]*Restaurant, len(cfg.Restaurants))
	for _, r := range cfg.Restaurants {
		e.Rests[r.ID] = &Restaurant{ID: r.ID, Loc: r.Loc, Prep: r.Prep}
	}
	e.Couriers = e.Couriers[:0:0]
	e.CourierByID = make(map[string]*Courier, len(cfg.Couriers))
	for _, c := range cfg.Couriers {
		cp := c.Cap
		if cp == 0 {
			cp = 1
		}
		e.Couriers = append(e.Couriers, &Courier{ID: c.ID, Token: c.Token, Seed: c.Loc, Loc: c.Loc, Cap: cp})
	}
	sort.Slice(e.Couriers, func(i, j int) bool { return e.Couriers[i].ID < e.Couriers[j].ID })
	for i, c := range e.Couriers {
		c.Idx = i
		e.CourierByID[c.ID] = c
	}
	e.Orders = nil
	e.OrderByID = map[string]*Order{}
	e.OrderPos = map[string]int{}
	e.Ledger = nil
	e.LedgerPos = map[string]int{}
	e.MaxAt = 0
	e.waiting = map[*Order]struct{}{}
	e.undelivered = map[*Order]struct{}{}
	e.nextSeq = 1
	e.fx = nil
	e.TotRestaurant, e.TotCourier, e.TotPlatform, e.valueDelivered = 0, 0, 0, 0
	if e.Policy != nil {
		e.Policy.Attach(e, 0)
	}
}

// OrderID builds the id of the seq-th order of generation gen. Zero-padded so that string
// order equals creation order.
func OrderID(gen, seq int) string { return fmt.Sprintf("o%03d-%07d", gen, seq) }

// TakeEffects returns and clears the effects recorded since the last call.
func (e *Engine) TakeEffects() []Effect {
	fx := e.fx
	e.fx = nil
	return fx
}

// Waiting returns whether o is accepted and undispatched.
func (e *Engine) Waiting(o *Order) bool { _, ok := e.waiting[o]; return ok }

// WaitingOrders returns the waiting orders in creation order.
func (e *Engine) WaitingOrders() []*Order {
	out := make([]*Order, 0, len(e.waiting))
	for o := range e.waiting {
		out = append(out, o)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Seq < out[j].Seq })
	return out
}

// NumWaiting is the number of waiting orders.
func (e *Engine) NumWaiting() int { return len(e.waiting) }

// ---- primitives (shared by live operation and replay) ----

func (e *Engine) addOrder(o *Order) {
	e.Orders = append(e.Orders, o)
	e.OrderByID[o.ID] = o
	e.OrderPos[o.ID] = len(e.Orders) - 1
	e.waiting[o] = struct{}{}
	e.undelivered[o] = struct{}{}
	if o.Seq >= e.nextSeq {
		e.nextSeq = o.Seq + 1
	}
}

// applyRoute gives c a route. A courier not on its way leaves at once, at `at`.
func (c *Courier) applyRoute(stops []Stop, at int) {
	c.Route = stops
	switch {
	case len(stops) == 0:
		c.OnWay = false
	case !c.OnWay:
		c.OnWay = true
		c.LeftAt = at
	}
}

func (e *Engine) doDispatch(o *Order, c *Courier, at int) {
	delete(e.waiting, o)
	o.Status = Dispatched
	o.Courier = c
	o.Dispatched = at
	c.Held = append(c.Held, o)
	route := make([]Stop, 0, len(c.Route)+2)
	route = append(route, c.Route...)
	route = append(route, Stop{o, true}, Stop{o, false})
	c.applyRoute(route, at)
}

// doReport applies a report of c's first stop: shared travel pay, the order's status, the
// courier's location, and the ledger row of a delivery.
func (e *Engine) doReport(c *Courier, at int) {
	stop := c.Route[0]
	o := stop.O
	there := stop.Loc()
	aboard := 0
	for _, h := range c.Held {
		if h.Status == PickedUp {
			aboard++
		}
	}
	if aboard > 0 {
		share := 10 * Dist(c.Loc, there) / aboard
		for _, h := range c.Held {
			if h.Status == PickedUp {
				h.Pay += share
			}
		}
	}
	c.Route = append([]Stop(nil), c.Route[1:]...)
	c.OnWay = false
	c.Loc = there
	if stop.Pickup {
		o.Status = PickedUp
		o.PickedUp = at
		return
	}
	o.Status = Delivered
	o.DeliveredA = at
	for i, h := range c.Held {
		if h == o {
			c.Held = append(c.Held[:i:i], c.Held[i+1:]...)
			break
		}
	}
	c.Delivered++
	delete(e.undelivered, o)
	r, cp, pf := Split(o.Price, o.Pay)
	e.Ledger = append(e.Ledger, &LedgerEntry{Order: o, Courier: c, Restaurant: r, CourierPay: cp, Platform: pf})
	e.LedgerPos[o.ID] = len(e.Ledger) - 1
	e.TotRestaurant += r
	e.TotCourier += cp
	e.TotPlatform += pf
	e.valueDelivered += Value(o.Price, at-o.PromisedBy)
}

func stopsOf(ids []string, byID map[string]*Order) ([]Stop, error) {
	out := make([]Stop, 0, len(ids))
	for _, s := range ids {
		if len(s) < 2 || (s[0] != 'p' && s[0] != 'd') {
			return nil, fmt.Errorf("bad stop %q", s)
		}
		o := byID[s[1:]]
		if o == nil {
			return nil, fmt.Errorf("stop names unknown order %q", s[1:])
		}
		out = append(out, Stop{o, s[0] == 'p'})
	}
	return out, nil
}

func stopIDs(stops []Stop) []string {
	out := make([]string, 0, len(stops))
	for _, s := range stops {
		if s.Pickup {
			out = append(out, "p"+s.O.ID)
		} else {
			out = append(out, "d"+s.O.ID)
		}
	}
	return out
}

// Apply replays one journaled effect. It does not involve the policy.
func (e *Engine) Apply(f Effect) error {
	switch f.K {
	case "o":
		r := e.Rests[f.Rest]
		if r == nil {
			return fmt.Errorf("effect names unknown restaurant %q", f.Rest)
		}
		e.addOrder(&Order{ID: f.Order, Seq: f.Seq, Customer: f.Customer, Rest: r,
			Drop: Loc{f.X, f.Y}, Price: f.Price, PlacedAt: f.PlacedAt, ReadyAt: f.ReadyAt,
			PromisedBy: f.PromisedBy, Dispatched: -1, PickedUp: -1, DeliveredA: -1, PlanIdx: -1})
	case "d":
		o, c := e.OrderByID[f.Order], e.CourierByID[f.Courier]
		if o == nil || c == nil {
			return fmt.Errorf("dispatch names unknown order or courier")
		}
		e.doDispatch(o, c, f.At)
	case "p", "v":
		c := e.CourierByID[f.Courier]
		if c == nil || len(c.Route) == 0 {
			return fmt.Errorf("report by a courier with no route")
		}
		e.doReport(c, f.At)
	case "r":
		c := e.CourierByID[f.Courier]
		if c == nil {
			return fmt.Errorf("route names unknown courier")
		}
		stops, err := stopsOf(f.Stops, e.OrderByID)
		if err != nil {
			return err
		}
		c.applyRoute(stops, f.At)
	default:
		return fmt.Errorf("unknown effect %q", f.K)
	}
	return nil
}

// Settle is called after a replay or an import to rebuild policy state.
func (e *Engine) Settle() {
	if e.Policy != nil {
		e.Policy.Attach(e, e.MaxAt)
	}
}

// ---- operations ----

// Place handles an order. ok is false when the order is refused.
func (e *Engine) Place(customer string, r *Restaurant, drop Loc, price, at int) (o *Order, out Outcome, ok bool) {
	ready := at + r.Prep
	o = &Order{
		ID: OrderID(e.Gen, e.nextSeq), Seq: e.nextSeq, Customer: customer, Rest: r, Drop: drop,
		Price: price, Status: Placed, PlacedAt: at, ReadyAt: ready,
		PromisedBy: ready + Travel(r.Loc, drop) + Slack,
		Dispatched: -1, PickedUp: -1, DeliveredA: -1, PlanIdx: -1,
	}
	if !e.Policy.Admit(o, at) {
		return nil, Outcome{}, false
	}
	e.addOrder(o)
	e.fx = append(e.fx, Effect{K: "o", Order: o.ID, Seq: o.Seq, Customer: customer, Rest: r.ID,
		X: drop.X, Y: drop.Y, Price: price, PlacedAt: at, ReadyAt: ready, PromisedBy: o.PromisedBy})
	return o, e.decide(at, nil), true
}

// Report error codes.
const (
	ErrWrongOrder = "wrong_order"
	ErrWrongState = "wrong_state"
	ErrNotReady   = "not_ready"
)

// Report handles a picked_up or delivered report.
func (e *Engine) Report(c *Courier, event, orderID string, at int) (code string, out Outcome) {
	var o *Order
	for _, h := range c.Held {
		if h.ID == orderID {
			o = h
			break
		}
	}
	if o == nil {
		return ErrWrongOrder, Outcome{}
	}
	pickup := event == "picked_up"
	if len(c.Route) == 0 || c.Route[0].O != o || c.Route[0].Pickup != pickup {
		return ErrWrongState, Outcome{}
	}
	if pickup && at < o.ReadyAt {
		return ErrNotReady, Outcome{}
	}
	e.doReport(c, at)
	k := "v"
	if pickup {
		k = "p"
	}
	e.fx = append(e.fx, Effect{K: k, Order: o.ID, Courier: c.ID, At: at})
	e.Policy.Advance(c)
	return "", e.decide(at, c)
}

// Tick lets the policy act.
func (e *Engine) Tick(at int) Outcome { return e.decide(at, nil) }

// validRoute reports whether stops is exactly what c's held orders still need, each order's
// pickup before its dropoff.
func validRoute(c *Courier, stops []Stop) bool {
	need := 0
	for _, o := range c.Held {
		need++
		if o.Status == Dispatched {
			need++
		}
	}
	if len(stops) != need {
		return false
	}
	pickAt := map[*Order]int{}
	seen := map[Stop]bool{}
	for i, s := range stops {
		if s.O == nil || s.O.Courier != c || s.O.Status == Delivered || seen[s] {
			return false
		}
		if s.Pickup && s.O.Status != Dispatched {
			return false
		}
		seen[s] = true
		if s.Pickup {
			pickAt[s.O] = i
		} else if p, ok := pickAt[s.O]; s.O.Status == Dispatched && (!ok || p > i) {
			return false
		}
	}
	return true
}

func sameStops(a, b []Stop) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func (e *Engine) setRoute(c *Courier, stops []Stop, at int) {
	c.applyRoute(append([]Stop(nil), stops...), at)
	e.fx = append(e.fx, Effect{K: "r", Courier: c.ID, At: at, Stops: stopIDs(stops)})
}

func (e *Engine) dispatch(o *Order, c *Courier, at int) {
	e.doDispatch(o, c, at)
	e.fx = append(e.fx, Effect{K: "d", Order: o.ID, Courier: c.ID, At: at})
}

// decide runs the policy, applies its dispatches and routes after checking them, then the
// safety net for invariant 4.
func (e *Engine) decide(at int, own *Courier) Outcome {
	first0 := map[*Courier]Stop{}
	for _, c := range e.Couriers {
		if c != own && c.OnWay && len(c.Route) > 0 {
			first0[c] = c.Route[0]
		}
	}
	pairs, routes := e.Policy.Decide(at, own)
	var out Outcome
	for _, p := range pairs {
		if !e.Waiting(p.Order) || len(p.Courier.Held) >= p.Courier.Cap {
			continue
		}
		e.dispatch(p.Order, p.Courier, at)
		out.Pairs = append(out.Pairs, p)
	}
	seen := map[*Courier]bool{}
	for _, ru := range routes {
		c := ru.Courier
		if seen[c] || !validRoute(c, ru.Stops) || sameStops(c.Route, ru.Stops) {
			continue
		}
		if f, ok := first0[c]; ok && ru.Stops[0] != f {
			continue
		}
		seen[c] = true
		e.setRoute(c, ru.Stops, at)
		out.Routes = append(out.Routes, ru)
	}
	// Invariant 4: never leave a courier idle while an order is undispatched at or past its promise
	// (non-strict: firing on the tick the promise falls on costs nothing and buys a tick of margin).
	for {
		var best *Order
		for o := range e.waiting {
			if o.PromisedBy <= at && (best == nil || o.Seq < best.Seq) {
				best = o
			}
		}
		if best == nil {
			break
		}
		var idle *Courier
		bd := -1
		for _, c := range e.Couriers {
			if len(c.Held) == 0 {
				if d := Dist(c.Loc, best.Rest.Loc); bd < 0 || d < bd {
					idle, bd = c, d
				}
			}
		}
		if idle == nil {
			break
		}
		e.Policy.Forget(best)
		e.dispatch(best, idle, at)
		e.Policy.Adopt(idle, best)
		out.Pairs = append(out.Pairs, Pair{idle, best})
	}
	// The courier whose report is answered leaves at once for its first stop.
	if own != nil && len(own.Route) > 0 && !own.OnWay {
		e.setRoute(own, own.Route, at)
	}
	return out
}

// Summary figures.
type Summary struct {
	At, Accepted, Delivered, Value, RestaurantTotal, CourierTotal, PlatformTotal int
}

// Summarize computes the summary (§9) as of the highest accepted at.
func (e *Engine) Summarize() Summary {
	v := e.valueDelivered
	for o := range e.undelivered {
		if e.MaxAt > o.PromisedBy+LateLimit {
			v -= o.Price / 2
		}
	}
	return Summary{At: e.MaxAt, Accepted: len(e.Orders), Delivered: len(e.Ledger), Value: v,
		RestaurantTotal: e.TotRestaurant, CourierTotal: e.TotCourier, PlatformTotal: e.TotPlatform}
}

// SummarizeAt computes the summary as the day stood at asOf (0 to MaxAt).
func (e *Engine) SummarizeAt(asOf int) Summary {
	s := Summary{At: asOf}
	// orders are in placed_at order: count those placed by asOf
	n := sort.Search(len(e.Orders), func(i int) bool { return e.Orders[i].PlacedAt > asOf })
	s.Accepted = n
	for _, o := range e.Orders[:n] {
		if o.Status == Delivered && o.DeliveredA <= asOf {
			s.Value += Value(o.Price, o.DeliveredA-o.PromisedBy)
		} else if asOf > o.PromisedBy+LateLimit {
			s.Value -= o.Price / 2
		}
	}
	for _, l := range e.Ledger {
		if l.Order.DeliveredA <= asOf {
			s.Delivered++
			s.RestaurantTotal += l.Restaurant
			s.CourierTotal += l.CourierPay
			s.PlatformTotal += l.Platform
		}
	}
	return s
}
