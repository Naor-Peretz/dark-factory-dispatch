// Package engine is the Dispatch state machine: restaurants, couriers, orders, the ledger
// and the dispatch policy. It is pure and single-threaded; the caller serialises access.
package engine

import (
	"fmt"
	"sort"
)

// Rules of the world (spec §3, §6, §9).
const (
	SecPerBlock = 20
	Slack       = 900
	LateLimit   = 1800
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
	PlanIdx    int // policy scratch: index of the courier whose plan holds the order, or -1
}

// Courier is a person who carries orders.
type Courier struct {
	Idx       int
	ID        string
	Token     string
	Seed      Loc
	Loc       Loc
	Order     *Order
	Delivered int
	FreeAt    int // when the current order will be delivered (valid while Order != nil)
	FreeLoc   Loc // where the courier will be then
	Plan      []*Order
}

// Status of a courier: idle, to_pickup or to_dropoff.
func (c *Courier) Status() string {
	if c.Order == nil {
		return "idle"
	}
	if c.Order.Status == PickedUp {
		return "to_dropoff"
	}
	return "to_pickup"
}

// LedgerEntry is the split of one delivered order.
type LedgerEntry struct {
	Order      *Order
	Courier    *Courier
	Restaurant int
	CourierPay int
	Platform   int
}

// Split is spec §9's three-way split, in integers.
func Split(price, blocks int) (restaurant, courier, platform int) {
	restaurant = price * 70 / 100
	courier = 600 + 10*blocks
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

// CourierCfg configures a courier.
type CourierCfg struct {
	ID    string
	Loc   Loc
	Token string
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

// Policy decides admissions and dispatches.
type Policy interface {
	// Attach is called when all state was replaced or restored; it rebuilds plans.
	Attach(e *Engine, now int)
	// Admit decides whether to accept o (not yet registered). If it accepts, the policy
	// has recorded o in its own plans.
	Admit(o *Order, now int) bool
	// Decide returns the dispatches to issue at now, and forgets those orders.
	Decide(now int) []Pair
	// Forget removes o from the policy's plans (it is being dispatched by the engine).
	Forget(o *Order)
}

// Effect is one state change, journaled so state can be rebuilt without the policy.
type Effect struct {
	K       string `json:"k"`
	Order   string `json:"o,omitempty"`
	Courier string `json:"c,omitempty"`
	At      int    `json:"at,omitempty"`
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
		e.Couriers = append(e.Couriers, &Courier{ID: c.ID, Token: c.Token, Seed: c.Loc, Loc: c.Loc})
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

func (e *Engine) doDispatch(o *Order, c *Courier, at int) {
	delete(e.waiting, o)
	o.Status = Dispatched
	o.Courier = c
	o.Dispatched = at
	c.Order = o
	pick := at + Travel(c.Loc, o.Rest.Loc)
	if pick < o.ReadyAt {
		pick = o.ReadyAt
	}
	c.FreeAt = pick + Travel(o.Rest.Loc, o.Drop)
	c.FreeLoc = o.Drop
}

func (e *Engine) doPickup(o *Order, c *Courier, at int) {
	o.Status = PickedUp
	o.PickedUp = at
	c.Loc = o.Rest.Loc
	c.FreeAt = at + Travel(o.Rest.Loc, o.Drop)
	c.FreeLoc = o.Drop
}

func (e *Engine) doDeliver(o *Order, c *Courier, at int) {
	o.Status = Delivered
	o.DeliveredA = at
	c.Loc = o.Drop
	c.Order = nil
	c.Delivered++
	delete(e.undelivered, o)
	r, cp, pf := Split(o.Price, Dist(o.Rest.Loc, o.Drop))
	e.Ledger = append(e.Ledger, &LedgerEntry{Order: o, Courier: c, Restaurant: r, CourierPay: cp, Platform: pf})
	e.LedgerPos[o.ID] = len(e.Ledger) - 1
	e.TotRestaurant += r
	e.TotCourier += cp
	e.TotPlatform += pf
	e.valueDelivered += Value(o.Price, at-o.PromisedBy)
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
	case "d", "p", "v":
		o, c := e.OrderByID[f.Order], e.CourierByID[f.Courier]
		if o == nil || c == nil {
			return fmt.Errorf("effect %s names unknown order or courier", f.K)
		}
		switch f.K {
		case "d":
			e.doDispatch(o, c, f.At)
		case "p":
			e.doPickup(o, c, f.At)
		default:
			e.doDeliver(o, c, f.At)
		}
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
func (e *Engine) Place(customer string, r *Restaurant, drop Loc, price, at int) (o *Order, disp []Pair, ok bool) {
	ready := at + r.Prep
	o = &Order{
		ID: OrderID(e.Gen, e.nextSeq), Seq: e.nextSeq, Customer: customer, Rest: r, Drop: drop,
		Price: price, Status: Placed, PlacedAt: at, ReadyAt: ready,
		PromisedBy: ready + Travel(r.Loc, drop) + Slack,
		Dispatched: -1, PickedUp: -1, DeliveredA: -1, PlanIdx: -1,
	}
	if !e.Policy.Admit(o, at) {
		return nil, nil, false
	}
	e.addOrder(o)
	e.fx = append(e.fx, Effect{K: "o", Order: o.ID, Seq: o.Seq, Customer: customer, Rest: r.ID,
		X: drop.X, Y: drop.Y, Price: price, PlacedAt: at, ReadyAt: ready, PromisedBy: o.PromisedBy})
	disp = e.decide(at)
	return o, disp, true
}

// Report error codes.
const (
	ErrWrongOrder = "wrong_order"
	ErrWrongState = "wrong_state"
	ErrNotReady   = "not_ready"
)

// Report handles a picked_up or delivered report.
func (e *Engine) Report(c *Courier, event, orderID string, at int) (code string, disp []Pair) {
	o := c.Order
	if o == nil || o.ID != orderID {
		return ErrWrongOrder, nil
	}
	switch event {
	case "picked_up":
		if o.Status != Dispatched {
			return ErrWrongState, nil
		}
		if at < o.ReadyAt {
			return ErrNotReady, nil
		}
		e.doPickup(o, c, at)
		e.fx = append(e.fx, Effect{K: "p", Order: o.ID, Courier: c.ID, At: at})
	default: // delivered
		if o.Status != PickedUp {
			return ErrWrongState, nil
		}
		e.doDeliver(o, c, at)
		e.fx = append(e.fx, Effect{K: "v", Order: o.ID, Courier: c.ID, At: at})
	}
	return "", e.decide(at)
}

// Tick lets the policy act.
func (e *Engine) Tick(at int) []Pair { return e.decide(at) }

// decide runs the policy and then the safety net for invariant 4, applying the dispatches.
func (e *Engine) decide(at int) []Pair {
	pairs := e.Policy.Decide(at)
	out := make([]Pair, 0, len(pairs))
	usedC := map[*Courier]bool{}
	for _, p := range pairs {
		if p.Courier.Order != nil || usedC[p.Courier] || !e.Waiting(p.Order) {
			continue
		}
		e.apply(p, at)
		usedC[p.Courier] = true
		out = append(out, p)
	}
	// Safety net: never leave a courier idle while an order is undispatched past its promise.
	for {
		var idle *Courier
		var best *Order
		for o := range e.waiting {
			if o.PromisedBy < at && (best == nil || o.Seq < best.Seq) {
				best = o
			}
		}
		if best == nil {
			break
		}
		bd := -1
		for _, c := range e.Couriers {
			if c.Order == nil {
				if d := Dist(c.Loc, best.Rest.Loc); bd < 0 || d < bd {
					idle, bd = c, d
				}
			}
		}
		if idle == nil {
			break
		}
		e.Policy.Forget(best)
		p := Pair{idle, best}
		e.apply(p, at)
		out = append(out, p)
	}
	return out
}

func (e *Engine) apply(p Pair, at int) {
	e.doDispatch(p.Order, p.Courier, at)
	e.fx = append(e.fx, Effect{K: "d", Order: p.Order.ID, Courier: p.Courier.ID, At: at})
}

// Summary figures as of e.MaxAt.
type Summary struct {
	At, Accepted, Delivered, Value, RestaurantTotal, CourierTotal, PlatformTotal int
}

// Summarize computes the summary (§9).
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
