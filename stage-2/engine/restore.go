package engine

import "fmt"

// OrderRec is an order as stored in a state document.
type OrderRec struct {
	ID         string
	Seq        int
	Customer   string
	Rest       string
	Drop       Loc
	Price      int
	Status     int
	PlacedAt   int
	ReadyAt    int
	PromisedBy int
	Courier    string
	Dispatched int
	PickedUp   int
	Delivered  int
	Pay        int
}

// CourierRec is a courier's mutable state as stored in a state document.
type CourierRec struct {
	ID        string
	Loc       Loc
	Delivered int
	Held      []string // order ids, in dispatch order
	Route     []string // "p<id>" / "d<id>" per stop
	OnWay     bool
	LeftAt    int
}

// LedgerRec is one ledger row as stored in a state document.
type LedgerRec struct {
	OrderID    string
	Restaurant int
	CourierPay int
	Platform   int
}

// Restore replaces all state with a transferred day. ledger lists the delivered orders in
// the order their reports were accepted. The caller has validated the document; Restore
// re-checks only what it needs to stay consistent.
func (e *Engine) Restore(cfg Config, gen, maxAt int, orders []OrderRec, couriers []CourierRec, ledger []LedgerRec) error {
	e.Reset(cfg, gen)
	for _, r := range orders {
		rest := e.Rests[r.Rest]
		if rest == nil {
			return fmt.Errorf("unknown restaurant %q", r.Rest)
		}
		o := &Order{ID: r.ID, Seq: r.Seq, Customer: r.Customer, Rest: rest, Drop: r.Drop,
			Price: r.Price, Status: r.Status, PlacedAt: r.PlacedAt, ReadyAt: r.ReadyAt,
			PromisedBy: r.PromisedBy, Dispatched: r.Dispatched, PickedUp: r.PickedUp,
			DeliveredA: r.Delivered, Pay: r.Pay, PlanIdx: -1}
		e.addOrder(o)
		if r.Status != Placed {
			c := e.CourierByID[r.Courier]
			if c == nil {
				return fmt.Errorf("order %s names unknown courier %q", r.ID, r.Courier)
			}
			o.Courier = c
			delete(e.waiting, o)
			if r.Status == Delivered {
				delete(e.undelivered, o)
			}
		}
	}
	for _, cr := range couriers {
		c := e.CourierByID[cr.ID]
		if c == nil {
			return fmt.Errorf("unknown courier %q", cr.ID)
		}
		c.Loc, c.Delivered = cr.Loc, cr.Delivered
		for _, id := range cr.Held {
			o := e.OrderByID[id]
			if o == nil || o.Courier != c || (o.Status != Dispatched && o.Status != PickedUp) {
				return fmt.Errorf("courier %s holds %q wrongly", c.ID, id)
			}
			c.Held = append(c.Held, o)
		}
		if len(c.Held) > c.Cap {
			return fmt.Errorf("courier %s holds more than its capacity", c.ID)
		}
		stops, err := stopsOf(cr.Route, e.OrderByID)
		if err != nil {
			return err
		}
		if !validRoute(c, stops) {
			return fmt.Errorf("courier %s has an invalid route", c.ID)
		}
		c.Route = stops
		c.OnWay = cr.OnWay && len(stops) > 0
		c.LeftAt = cr.LeftAt
	}
	for _, o := range e.Orders {
		if (o.Status == Dispatched || o.Status == PickedUp) && func() bool {
			for _, h := range o.Courier.Held {
				if h == o {
					return false
				}
			}
			return true
		}() {
			return fmt.Errorf("order %s is in flight but its courier does not hold it", o.ID)
		}
	}
	for _, lr := range ledger {
		o := e.OrderByID[lr.OrderID]
		if o == nil || o.Status != Delivered {
			return fmt.Errorf("ledger names order %q that is not delivered", lr.OrderID)
		}
		e.Ledger = append(e.Ledger, &LedgerEntry{Order: o, Courier: o.Courier, Restaurant: lr.Restaurant,
			CourierPay: lr.CourierPay, Platform: lr.Platform})
		e.LedgerPos[o.ID] = len(e.Ledger) - 1
		e.TotRestaurant += lr.Restaurant
		e.TotCourier += lr.CourierPay
		e.TotPlatform += lr.Platform
		e.valueDelivered += Value(o.Price, o.DeliveredA-o.PromisedBy)
	}
	e.MaxAt = maxAt
	e.Settle()
	return nil
}
