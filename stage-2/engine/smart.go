package engine

// Smart is the shipped dispatch policy.
//
// Every courier has a plan: the stops of its route followed by, interleaved wherever they fit,
// the pickup and dropoff of every order planned for it and not yet dispatched. A plan is only
// the service's intent until an order is dispatched. Plans are evaluated exactly, because
// couriers move deterministically (spec §7): from when and where a courier left it travels to
// each stop in turn, waits for the food at a pickup, and so on down the plan.
//
// Admission. An order's pickup and dropoff go to the pair of plan positions that raises the
// value of the plans most, and the order is refused when that gain, less the price of the
// courier time it uses, falls short of a bar, or when it would make any accepted order
// impossible (a courier holding more than its capacity, leaving for a pickup after the order's
// promise, or an order more than 1800 s late). A courier already on its way keeps its next
// stop: nothing is planned before it.
//
// Congestion. The price of courier time is nil while the fleet has room and rises with how full
// it is: the larger of (a) the share of couriers holding a planned order they have no room to
// carry yet (from G1 to G0 thousandths of the fleet) and (b) the load, the orders held over the
// capacity of the whole fleet (from L1 to L0 thousandths). Charged, an order pays WMilli per
// courier second it uses, scaled by how long it waits for its courier (up to Q0 seconds), so a
// busy day turns away the orders that earn least for the time they take. Both measures are
// shares of the fleet with no courier count in them (the load counts capacity slots, so a
// courier that can carry four weighs four), and the acceptance bar is flat.
//
// Dispatch. A courier with room is sent the planned orders whose pickups come first in its
// plan, at once; its route becomes the plan's stops for the orders it then holds.
type Smart struct {
	e *Engine

	// ThetaPM: the bar, in thousandths of the price.
	ThetaPM int
	// WMilli: the price of a courier-second in thousandths of an agora, at full congestion.
	WMilli int
	// Q0: seconds an order waits for its courier at which that price applies in full.
	Q0 int
	// G1, G0: share of the fleet with a backlog (thousandths) below which courier time is free
	// and at which it is at full price.
	G1, G0 int
	// L1, L0: the same for the load (orders held over fleet capacity).
	L1, L0 int
	// NoReorder turns off the reordering of a reporting courier's remaining stops (the
	// starting policy keeps the plan's order).
	NoReorder bool

	baseV, baseE, baseB []int
	lastTs              int // when the courier was free to leave for the inserted pickup
}

// NewSmart returns the shipped policy with its tuned parameters.
func NewSmart() *Smart {
	return &Smart{ThetaPM: 550, WMilli: 1800, Q0: 1200, G1: 5, G0: 500, L1: 200, L0: 700}
}

// walk runs courier c through its plan, with the pickup and dropoff of ins (if any) inserted
// at positions pi and di of the combined list. It returns the plan's value, when the courier
// is free after it, and how many things make it impossible.
func (s *Smart) walk(c *Courier, now int, ins *Order, pi, di int) (val, end, bad int) {
	t, loc := now, c.Loc
	if c.OnWay {
		t = c.LeftAt
	}
	hold := len(c.Held)
	plan := c.Plan
	n := len(plan)
	if ins != nil {
		n += 2
	}
	idx := 0
	for k := 0; k < n; k++ {
		var st Stop
		switch {
		case ins != nil && k == pi:
			st = Stop{ins, true}
			s.lastTs = t
		case ins != nil && k == di:
			st = Stop{ins, false}
		default:
			st = plan[idx]
			idx++
		}
		o := st.O
		there := st.Loc()
		arr := t + Travel(loc, there)
		if st.Pickup {
			if o.Status != PickedUp && t > o.PromisedBy {
				bad++
			}
			if o.Status == Placed {
				hold++
				if hold > c.Cap {
					bad++
				}
			}
			if arr < o.ReadyAt {
				arr = o.ReadyAt
			}
		} else {
			late := arr - o.PromisedBy
			val += Value(o.Price, late)
			if late > LateLimit {
				bad++
			}
			hold--
		}
		t, loc = arr, there
	}
	return val, t, bad
}

func (s *Smart) bases(now int) {
	n := len(s.e.Couriers)
	if cap(s.baseV) < n {
		s.baseV, s.baseE, s.baseB = make([]int, n), make([]int, n), make([]int, n)
	}
	s.baseV, s.baseE, s.baseB = s.baseV[:n], s.baseE[:n], s.baseB[:n]
	for i, c := range s.e.Couriers {
		s.baseV[i], s.baseE[i], s.baseB[i] = s.walk(c, now, nil, -1, -1)
	}
}

// congestion is how congested the fleet is, 0..1000: 0 is free courier time, 1000 full price.
func (s *Smart) congestion() int {
	if len(s.e.Couriers) == 0 {
		return 0
	}
	backlog := 0
	for _, c := range s.e.Couriers {
		for _, st := range c.Plan {
			if st.Pickup && st.O.Status == Placed {
				backlog++
				break
			}
		}
	}
	g := clamp((backlog*1000-s.G1*len(s.e.Couriers))*1000/(len(s.e.Couriers)*(s.G0-s.G1)), 0, 1000)
	held, slots := 0, 0
	for _, c := range s.e.Couriers {
		held += len(c.Held)
		slots += c.Cap
	}
	l := clamp((held*1000/slots-s.L1)*1000/(s.L0-s.L1), 0, 1000)
	if l > g {
		return l
	}
	return g
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

type cand struct {
	c      *Courier
	pi, di int
}

// bestInsert finds the best place for o. With force the order is placed even if it is a poor
// fit (used when plans are rebuilt); otherwise the place must clear the admission bar.
func (s *Smart) bestInsert(o *Order, now int, force bool) (best cand, ok bool) {
	gate := 1000
	minGain := -1 << 60
	if !force {
		gate = s.congestion()
		minGain = s.ThetaPM * o.Price
	}
	bestScore := 0
	for i, c := range s.e.Couriers {
		lo := 0
		if c.OnWay {
			lo = 1
		}
		n := len(c.Plan)
		for pi := lo; pi <= n; pi++ {
			for di := pi + 1; di <= n+1; di++ {
				v, end, bad := s.walk(c, now, o, pi, di)
				if bad > s.baseB[i] && !force {
					continue
				}
				w := s.WMilli * gate / 1000
				if q := s.lastTs - now; q < s.Q0 {
					w = w * q / s.Q0
				}
				sc := (v-s.baseV[i])*1000 - w*(end-s.baseE[i])
				if sc < minGain {
					continue
				}
				if !ok || sc > bestScore {
					best, bestScore, ok = cand{c, pi, di}, sc, true
				}
			}
		}
	}
	return
}

func (s *Smart) insert(o *Order, b cand) {
	c := b.c
	plan := make([]Stop, 0, len(c.Plan)+2)
	idx := 0
	for k := 0; k < len(c.Plan)+2; k++ {
		switch k {
		case b.pi:
			plan = append(plan, Stop{o, true})
		case b.di:
			plan = append(plan, Stop{o, false})
		default:
			plan = append(plan, c.Plan[idx])
			idx++
		}
	}
	c.Plan = plan
	o.PlanIdx = c.Idx
}

// Attach rebuilds every plan: the routes, then the waiting orders.
func (s *Smart) Attach(e *Engine, now int) {
	s.e = e
	for _, c := range e.Couriers {
		c.Plan = append([]Stop(nil), c.Route...)
	}
	for _, o := range e.WaitingOrders() {
		o.PlanIdx = -1
	}
	for _, o := range e.WaitingOrders() {
		s.bases(now)
		if b, ok := s.bestInsert(o, now, true); ok {
			s.insert(o, b)
		}
	}
}

// Admit places o in the best plan positions, or refuses it.
func (s *Smart) Admit(o *Order, now int) bool {
	s.bases(now)
	b, ok := s.bestInsert(o, now, false)
	if !ok {
		return false
	}
	s.insert(o, b)
	return true
}

// Forget removes o's stops from its plan.
func (s *Smart) Forget(o *Order) {
	if o.PlanIdx < 0 {
		return
	}
	c := s.e.Couriers[o.PlanIdx]
	out := c.Plan[:0:0]
	for _, st := range c.Plan {
		if st.O != o {
			out = append(out, st)
		}
	}
	c.Plan = out
	o.PlanIdx = -1
}

// Adopt appends o's stops to c's plan.
func (s *Smart) Adopt(c *Courier, o *Order) {
	c.Plan = append(c.Plan, Stop{o, true}, Stop{o, false})
	o.PlanIdx = c.Idx
}

// Advance drops the reported first stop from c's plan.
func (s *Smart) Advance(c *Courier) {
	if len(c.Plan) > 0 {
		c.Plan = c.Plan[1:]
	}
}

// planOK reports whether every order in stops has its pickup before its dropoff.
func planOK(stops []Stop) bool {
	picked := map[*Order]bool{}
	for _, st := range stops {
		if st.Pickup {
			picked[st.O] = true
		} else if st.O.Status == Placed || st.O.Status == Dispatched {
			if !picked[st.O] {
				return false
			}
		}
	}
	return true
}

// reorder improves the order of the stops of a courier that has not left yet (the one whose
// report is being answered): it moves single stops while that raises the plan's value, or
// shortens it at the same value, without making the plan impossible.
func (s *Smart) reorder(c *Courier, now int) {
	n := len(c.Plan)
	if n < 3 {
		return
	}
	orig := c.Plan
	best := append([]Stop(nil), orig...)
	c.Plan = best
	bv, be, bb := s.walk(c, now, nil, -1, -1)
	for round := 0; round < 3; round++ {
		improved := false
		for i := 0; i < n; i++ {
			st := best[i]
			for j := 0; j < n; j++ {
				if j == i {
					continue
				}
				cand := make([]Stop, 0, n)
				for k, x := range best {
					if k != i {
						cand = append(cand, x)
					}
				}
				cand = append(cand, Stop{})
				copy(cand[j+1:], cand[j:])
				cand[j] = st
				if !planOK(cand) {
					continue
				}
				c.Plan = cand
				v, e, b := s.walk(c, now, nil, -1, -1)
				if b <= bb && (v > bv || (v == bv && e < be)) {
					best, bv, be, bb = cand, v, e, b
					improved = true
					break
				}
			}
			c.Plan = best
		}
		if !improved {
			break
		}
	}
	c.Plan = best
}

// Decide dispatches planned orders to couriers with room and returns the routes that follow.
func (s *Smart) Decide(now int, own *Courier) ([]Pair, []RouteUpdate) {
	var pairs []Pair
	var ups []RouteUpdate
	if own != nil && !s.NoReorder {
		s.reorder(own, now)
	}
	for _, c := range s.e.Couriers {
		var sent []*Order
		for len(c.Held)+len(sent) < c.Cap {
			var next *Order
			for _, st := range c.Plan {
				if st.Pickup && st.O.Status == Placed && !contains(sent, st.O) {
					next = st.O
					break
				}
			}
			if next == nil {
				break
			}
			sent = append(sent, next)
			pairs = append(pairs, Pair{c, next})
		}
		if len(sent) == 0 && c != own {
			continue
		}
		desired := make([]Stop, 0, len(c.Route)+2*len(sent))
		for _, st := range c.Plan {
			if st.O.Status != Placed || contains(sent, st.O) {
				desired = append(desired, st)
			}
		}
		current := append([]Stop(nil), c.Route...)
		for _, o := range sent {
			current = append(current, Stop{o, true}, Stop{o, false})
		}
		if !sameStops(current, desired) {
			ups = append(ups, RouteUpdate{c, desired})
		}
	}
	return pairs, ups
}

func contains(os []*Order, o *Order) bool {
	for _, x := range os {
		if x == o {
			return true
		}
	}
	return false
}
