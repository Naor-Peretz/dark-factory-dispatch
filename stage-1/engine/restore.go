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
}

// CourierRec is a courier's mutable state as stored in a state document.
type CourierRec struct {
	ID        string
	Loc       Loc
	Delivered int
}

// Restore replaces all state with a transferred day. ledger lists the delivered orders in
// the order their reports were accepted. The caller has validated the document; Restore
// re-checks only what it needs to stay consistent.
func (e *Engine) Restore(cfg Config, gen, maxAt int, orders []OrderRec, couriers []CourierRec, ledger []string) error {
	e.Reset(cfg, gen)
	for _, cr := range couriers {
		c := e.CourierByID[cr.ID]
		if c == nil {
			return fmt.Errorf("unknown courier %q", cr.ID)
		}
		c.Loc, c.Delivered = cr.Loc, cr.Delivered
	}
	for _, r := range orders {
		rest := e.Rests[r.Rest]
		if rest == nil {
			return fmt.Errorf("unknown restaurant %q", r.Rest)
		}
		o := &Order{ID: r.ID, Seq: r.Seq, Customer: r.Customer, Rest: rest, Drop: r.Drop,
			Price: r.Price, Status: r.Status, PlacedAt: r.PlacedAt, ReadyAt: r.ReadyAt,
			PromisedBy: r.PromisedBy, Dispatched: r.Dispatched, PickedUp: r.PickedUp,
			DeliveredA: r.Delivered, PlanIdx: -1}
		e.addOrder(o)
		if r.Status != Placed {
			c := e.CourierByID[r.Courier]
			if c == nil {
				return fmt.Errorf("order %s names unknown courier %q", r.ID, r.Courier)
			}
			o.Courier = c
			delete(e.waiting, o)
			switch r.Status {
			case Dispatched, PickedUp:
				if c.Order != nil {
					return fmt.Errorf("courier %s carries two orders", c.ID)
				}
				c.Order = o
				if r.Status == Dispatched {
					p := o.Dispatched + Travel(c.Loc, rest.Loc)
					if p < o.ReadyAt {
						p = o.ReadyAt
					}
					c.FreeAt = p + Travel(rest.Loc, o.Drop)
				} else {
					c.FreeAt = o.PickedUp + Travel(rest.Loc, o.Drop)
				}
				c.FreeLoc = o.Drop
			case Delivered:
				delete(e.undelivered, o)
				o.Courier = c
			}
		}
	}
	for _, id := range ledger {
		o := e.OrderByID[id]
		if o == nil || o.Status != Delivered {
			return fmt.Errorf("ledger names order %q that is not delivered", id)
		}
		r, cp, pf := Split(o.Price, Dist(o.Rest.Loc, o.Drop))
		e.Ledger = append(e.Ledger, &LedgerEntry{Order: o, Courier: o.Courier, Restaurant: r, CourierPay: cp, Platform: pf})
		e.LedgerPos[o.ID] = len(e.Ledger) - 1
		e.TotRestaurant += r
		e.TotCourier += cp
		e.TotPlatform += pf
		e.valueDelivered += Value(o.Price, o.DeliveredA-o.PromisedBy)
	}
	e.MaxAt = maxAt
	e.Settle()
	return nil
}
