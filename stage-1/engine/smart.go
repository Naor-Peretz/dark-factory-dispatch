package engine

import "sort"

// Smart is the shipped dispatch policy.
//
// An accepted order is not bound to a courier: every courier has a plan (an ordered list of
// waiting orders) that is only the service's intent. Plans are evaluated exactly, because
// couriers move deterministically (spec §7): from when and where a courier is next free it
// travels to the restaurant, waits for the food, carries it, and so on down the plan.
//
// Admission. An order goes where it raises the value of the plans most, and is refused when
// that gain falls short of a bar, or when it would make any accepted order impossible
// (dispatched after its promise, or more than 1800 s late).
//
// Congestion. When no courier holds a backlog (a planned order beyond the one it carries)
// courier time is worth nothing and the bar is the starting policy's (§12: three quarters of
// the price), so the policy then decides exactly as §12 does. As the share of the fleet
// holding a backlog grows to G0/1000, the bar falls to ThetaPM and an order is charged for
// the courier seconds it uses (WMilli, scaled by how long it waits for its courier, up to
// Q0 seconds), so a busy day turns away the orders that earn least for the time they take.
// The measure is a share of the fleet, so a small fleet is read as a large one is.
//
// Dispatch. An idle courier is sent the head of its plan at once.
type Smart struct {
	e *Engine

	// Theta0, ThetaPM: the bar, in thousandths of the price, with slack and at full
	// congestion.
	Theta0, ThetaPM int
	// WMilli: the price of a courier-second in thousandths of an agora, at full congestion.
	WMilli int
	// Q0: seconds an order waits for its courier at which that price applies in full.
	Q0 int
	// G1, G0: backlog share (thousandths of the fleet) at which congestion starts and is full.
	G1, G0 int

	baseV, baseE, baseB []int
	lastTs              int // when the courier was free to start the inserted order (set by run)
}

// NewSmart returns the shipped policy with its tuned parameters.
func NewSmart() *Smart {
	return &Smart{Theta0: 750, ThetaPM: 650, WMilli: 1200, Q0: 1200, G1: 5, G0: 150}
}

// congestion is how congested the fleet is, 0..1000: the share of couriers holding a
// backlog, as a fraction of G0.
func (s *Smart) congestion() int {
	if len(s.e.Couriers) == 0 {
		return 0
	}
	backlog := 0
	for _, c := range s.e.Couriers {
		if len(c.Plan) > 0 {
			backlog++
		}
	}
	g := (backlog*1000*1000/len(s.e.Couriers) - s.G1*1000) / (s.G0 - s.G1)
	if g < 0 {
		return 0
	}
	if g > 1000 {
		return 1000
	}
	return g
}

func (s *Smart) start(c *Courier, now int) (int, Loc) {
	if c.Order == nil {
		return now, c.Loc
	}
	t := c.FreeAt
	if t < now {
		t = now
	}
	return t, c.FreeLoc
}

// run walks courier c's plan, optionally with ins inserted before index pos, and returns the
// plan's value, when the courier is free after it, and how many of its orders would be
// dispatched after their promise or arrive more than 1800 s late.
func (s *Smart) run(c *Courier, now int, ins *Order, pos int) (val, end, bad int) {
	t, loc := s.start(c, now)
	n := len(c.Plan)
	for i := 0; i <= n; i++ {
		if i == pos && ins != nil {
			s.lastTs = t
			t, loc, val, bad = step(t, loc, val, bad, ins)
		}
		if i < n {
			t, loc, val, bad = step(t, loc, val, bad, c.Plan[i])
		}
	}
	return val, t, bad
}

func step(t int, loc Loc, val, bad int, o *Order) (int, Loc, int, int) {
	if t > o.PromisedBy {
		bad++
	}
	rl := o.Rest.Loc
	p := t + Travel(loc, rl)
	if p < o.ReadyAt {
		p = o.ReadyAt
	}
	late := p - o.ReadyAt - Slack
	if late > LateLimit {
		bad++
	}
	val += Value(o.Price, late)
	return p + Travel(rl, o.Drop), o.Drop, val, bad
}

func (s *Smart) bases(now int) {
	n := len(s.e.Couriers)
	if cap(s.baseV) < n {
		s.baseV, s.baseE, s.baseB = make([]int, n), make([]int, n), make([]int, n)
	}
	s.baseV, s.baseE, s.baseB = s.baseV[:n], s.baseE[:n], s.baseB[:n]
	for i, c := range s.e.Couriers {
		s.baseV[i], s.baseE[i], s.baseB[i] = s.run(c, now, nil, -1)
	}
}

type cand struct {
	c   *Courier
	pos int
}

// bestInsert finds the best place for o. With force the order is placed even if it is a
// poor fit (used when plans are rebuilt); otherwise the place must clear the admission bar.
func (s *Smart) bestInsert(o *Order, now int, force bool) (best cand, ok bool) {
	gate := 1000
	minGain := -1 << 60
	if !force {
		gate = s.congestion()
		minGain = (s.Theta0 - (s.Theta0-s.ThetaPM)*gate/1000) * o.Price
	}
	bestScore := 0
	for i, c := range s.e.Couriers {
		for pos := 0; pos <= len(c.Plan); pos++ {
			v, end, bad := s.run(c, now, o, pos)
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
				best, bestScore, ok = cand{c, pos}, sc, true
			}
		}
	}
	return
}

func (s *Smart) insert(o *Order, c *Courier, pos int) {
	c.Plan = append(c.Plan, nil)
	copy(c.Plan[pos+1:], c.Plan[pos:])
	c.Plan[pos] = o
	o.PlanIdx = c.Idx
}

// Attach rebuilds every plan from the waiting orders.
func (s *Smart) Attach(e *Engine, now int) {
	s.e = e
	for _, c := range e.Couriers {
		c.Plan = nil
	}
	for _, o := range e.WaitingOrders() {
		s.bases(now)
		if b, ok := s.bestInsert(o, now, true); ok {
			s.insert(o, b.c, b.pos)
		}
	}
}

// Admit places o in the best plan position, or refuses it.
func (s *Smart) Admit(o *Order, now int) bool {
	s.bases(now)
	b, ok := s.bestInsert(o, now, false)
	if !ok {
		return false
	}
	s.insert(o, b.c, b.pos)
	return true
}

// Forget removes o from its plan.
func (s *Smart) Forget(o *Order) {
	if o.PlanIdx < 0 {
		return
	}
	c := s.e.Couriers[o.PlanIdx]
	for i, x := range c.Plan {
		if x == o {
			c.Plan = append(c.Plan[:i], c.Plan[i+1:]...)
			break
		}
	}
	o.PlanIdx = -1
}

// Decide issues the dispatches due at now.
func (s *Smart) Decide(now int) []Pair {
	e := s.e
	var out []Pair
	idle := 0
	var overdue []*Order
	used := map[*Courier]bool{}
	for _, c := range e.Couriers {
		if c.Order == nil {
			if len(c.Plan) > 0 {
				h := c.Plan[0]
				s.Forget(h)
				out = append(out, Pair{c, h})
				continue
			}
			idle++
		}
		for _, o := range c.Plan {
			if o.PromisedBy < now {
				overdue = append(overdue, o)
			}
		}
	}
	if idle == 0 || len(overdue) == 0 {
		return out
	}
	// Invariant 4: an idle courier takes an order that is past its promise, oldest first.
	sort.Slice(overdue, func(i, j int) bool {
		if overdue[i].PromisedBy != overdue[j].PromisedBy {
			return overdue[i].PromisedBy < overdue[j].PromisedBy
		}
		return overdue[i].Seq < overdue[j].Seq
	})
	for _, o := range overdue {
		var bc *Courier
		bd := 0
		for _, c := range e.Couriers {
			if c.Order == nil && len(c.Plan) == 0 && !used[c] {
				if d := Dist(c.Loc, o.Rest.Loc); bc == nil || d < bd {
					bc, bd = c, d
				}
			}
		}
		if bc == nil {
			break
		}
		s.Forget(o)
		used[bc] = true
		out = append(out, Pair{bc, o})
	}
	return out
}
