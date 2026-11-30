package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"dispatch/engine"
)

// State transfer (spec §11). The document is the service's own format:
//
//	{"format": "dispatch-state/1", "reset": <the reset body>, "gen": n, "highest_at": n,
//	 "couriers": [...], "orders": [...], "ledger": [...], "idempotency": [...]}
const docFormat = "dispatch-state/1"

type docCourier struct {
	CourierID      string  `json:"courier_id"`
	Location       locJSON `json:"location"`
	DeliveredCount int     `json:"delivered_count"`
}

type docOrder struct {
	orderJSON
	Seq int `json:"seq"`
}

type docIdem struct {
	Scope       string          `json:"scope"`
	Key         string          `json:"key"`
	Path        string          `json:"path"`
	Fingerprint string          `json:"fingerprint"`
	Status      int             `json:"status"`
	Response    json.RawMessage `json:"response"`
}

type document struct {
	Format      string          `json:"format"`
	Reset       json.RawMessage `json:"reset"`
	Gen         int             `json:"gen"`
	HighestAt   int             `json:"highest_at"`
	Couriers    []docCourier    `json:"couriers"`
	Orders      []docOrder      `json:"orders"`
	Ledger      []ledgerJSON    `json:"ledger"`
	Idempotency []docIdem       `json:"idempotency"`
}

func (s *Server) resetBody() map[string]any {
	cfg := s.e.Cfg
	type loc = map[string]int
	lm := func(l engine.Loc) loc { return loc{"x": l.X, "y": l.Y} }
	rs := make([]any, 0, len(cfg.Restaurants))
	for _, r := range cfg.Restaurants {
		rs = append(rs, map[string]any{"restaurant_id": r.ID, "location": lm(r.Loc), "prep_seconds": r.Prep})
	}
	cs := make([]any, 0, len(cfg.Couriers))
	for _, c := range cfg.Couriers {
		cs = append(cs, map[string]any{"courier_id": c.ID, "location": lm(c.Loc), "token": c.Token})
	}
	us := make([]any, 0, len(cfg.Customers))
	for _, c := range cfg.Customers {
		us = append(us, map[string]any{"customer_id": c.ID, "token": c.Token})
	}
	return map[string]any{"restaurants": rs, "couriers": cs, "customers": us, "ops_token": cfg.OpsToken}
}

func (s *Server) export() result {
	reset, _ := json.Marshal(s.resetBody())
	d := document{Format: docFormat, Reset: reset, Gen: s.e.Gen, HighestAt: s.e.MaxAt,
		Couriers: []docCourier{}, Orders: make([]docOrder, 0, len(s.e.Orders)),
		Ledger: make([]ledgerJSON, 0, len(s.e.Ledger)), Idempotency: []docIdem{}}
	for _, c := range s.e.Couriers {
		d.Couriers = append(d.Couriers, docCourier{c.ID, c.Loc, c.Delivered})
	}
	for _, o := range s.e.Orders {
		d.Orders = append(d.Orders, docOrder{orderView(o), o.Seq})
	}
	for _, l := range s.e.Ledger {
		d.Ledger = append(d.Ledger, ledgerView(l))
	}
	keys := make([]string, 0, len(s.idem))
	for k := range s.idem {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		r := s.idem[k]
		d.Idempotency = append(d.Idempotency, docIdem{r.Scope, r.Key, r.Path, r.FP, r.Status, r.Body})
	}
	return jsonRes(200, d)
}

func (s *Server) importDoc(raw []byte) result {
	if err := s.applyImport(raw); err != nil {
		return invalid("not a state document produced by this service: " + err.Error())
	}
	rec, _ := json.Marshal(opRecord{T: "import", Doc: json.RawMessage(compactJSON(raw))})
	s.j.Append(oneLine(rec))
	return result{204, nil}
}

type parsedDoc struct {
	cfg      engine.Config
	gen, at  int
	couriers []engine.CourierRec
	orders   []engine.OrderRec
	ledger   []string
	idem     []*idemRec
}

// applyImport validates raw completely and only then replaces the state.
func (s *Server) applyImport(raw []byte) error {
	pd, err := parseDoc(raw)
	if err != nil {
		return err
	}
	if err := s.e.Restore(pd.cfg, pd.gen, pd.at, pd.orders, pd.couriers, pd.ledger); err != nil {
		// cannot happen after validation; the state may be half replaced
		return fmt.Errorf("restore: %w", err)
	}
	s.gen = pd.gen
	s.rebuildTokens()
	s.idem = make(map[string]*idemRec, len(pd.idem))
	for _, r := range pd.idem {
		s.idem[r.Scope+"\x00"+r.Key] = r
	}
	return nil
}

func nullableInt(m map[string]any, k string) (int, bool, bool) { // value, isNull, ok
	v, present := m[k]
	if !present {
		return 0, false, false
	}
	if v == nil {
		return -1, true, true
	}
	n, ok := getInt(m, k, 0, maxInt)
	return n, false, ok
}

func parseDoc(raw []byte) (*parsedDoc, error) {
	bad := func(format string, a ...any) (*parsedDoc, error) { return nil, fmt.Errorf(format, a...) }
	m, ok := parseObject(raw)
	if !ok || !exact(m, "format", "reset", "gen", "highest_at", "couriers", "orders", "ledger", "idempotency") {
		return bad("wrong top-level structure")
	}
	if f, _ := getStr(m, "format"); f != docFormat {
		return bad("unknown format")
	}
	rm, ok := m["reset"].(map[string]any)
	if !ok {
		return bad("reset")
	}
	cfg, ok := parseConfig(rm)
	if !ok {
		return bad("invalid reset section")
	}
	pd := &parsedDoc{cfg: cfg}
	if pd.gen, ok = getInt(m, "gen", 0, 1<<30); !ok {
		return bad("gen")
	}
	if pd.at, ok = getInt(m, "highest_at", 0, maxInt); !ok {
		return bad("highest_at")
	}
	rests := map[string]engine.RestCfg{}
	for _, r := range cfg.Restaurants {
		rests[r.ID] = r
	}
	custs := map[string]bool{}
	for _, c := range cfg.Customers {
		custs[c.ID] = true
	}
	couriers := map[string]bool{}
	for _, c := range cfg.Couriers {
		couriers[c.ID] = true
	}

	// couriers
	cl, ok := getList(m, "couriers")
	if !ok || len(cl) != len(cfg.Couriers) {
		return bad("couriers")
	}
	delivered := map[string]int{}
	seenC := map[string]bool{}
	for _, x := range cl {
		o, ok := x.(map[string]any)
		if !ok || !exact(o, "courier_id", "location", "delivered_count") {
			return bad("courier entry")
		}
		id, _ := getStr(o, "courier_id")
		loc, ok1 := getLoc(o, "location")
		n, ok2 := getInt(o, "delivered_count", 0, maxInt)
		if !couriers[id] || seenC[id] || !ok1 || !ok2 {
			return bad("courier entry")
		}
		seenC[id] = true
		delivered[id] = n
		pd.couriers = append(pd.couriers, engine.CourierRec{ID: id, Loc: loc, Delivered: n})
	}

	// orders
	ol, ok := getList(m, "orders")
	if !ok {
		return bad("orders")
	}
	byID := map[string]*engine.OrderRec{}
	active := map[string]bool{}
	doneBy := map[string]int{}
	lastPlaced, lastID, lastSeq := -1, "", 0
	statuses := map[string]int{"placed": engine.Placed, "dispatched": engine.Dispatched,
		"picked_up": engine.PickedUp, "delivered": engine.Delivered}
	for _, x := range ol {
		o, ok := x.(map[string]any)
		if !ok || !exact(o, "order_id", "seq", "customer_id", "restaurant_id", "dropoff", "price", "status",
			"placed_at", "ready_at", "promised_by", "courier_id", "dispatched_at", "picked_up_at", "delivered_at") {
			return bad("order entry")
		}
		var r engine.OrderRec
		var ok1, ok2, ok3, ok4, ok5, ok6, ok7, ok8, ok9 bool
		r.ID, ok1 = getNonEmpty(o, "order_id")
		r.Seq, ok2 = getInt(o, "seq", 1, maxInt)
		r.Customer, ok3 = getStr(o, "customer_id")
		r.Rest, ok4 = getStr(o, "restaurant_id")
		r.Drop, ok5 = getLoc(o, "dropoff")
		r.Price, ok6 = getInt(o, "price", 1000, 100000)
		st, _ := getStr(o, "status")
		r.Status, ok7 = statuses[st]
		r.PlacedAt, ok8 = getInt(o, "placed_at", 0, maxInt)
		r.ReadyAt, ok9 = getInt(o, "ready_at", 0, maxInt)
		pb, ok10 := getInt(o, "promised_by", 0, maxInt)
		if !(ok1 && ok2 && ok3 && ok4 && ok5 && ok6 && ok7 && ok8 && ok9 && ok10) {
			return bad("order %q has an invalid field", r.ID)
		}
		r.PromisedBy = pb
		rest, known := rests[r.Rest]
		if !known || !custs[r.Customer] || byID[r.ID] != nil {
			return bad("order %q references something unknown or repeats an id", r.ID)
		}
		if r.ReadyAt != r.PlacedAt+rest.Prep || pb != r.ReadyAt+engine.Travel(rest.Loc, r.Drop)+engine.Slack {
			return bad("order %q has inconsistent times", r.ID)
		}
		if r.PlacedAt < lastPlaced || (r.PlacedAt == lastPlaced && r.ID <= lastID) || r.Seq <= lastSeq {
			return bad("orders are not in order")
		}
		lastPlaced, lastID, lastSeq = r.PlacedAt, r.ID, r.Seq
		cid, cnull := o["courier_id"], o["courier_id"] == nil
		var dsp, pck, dlv int
		var n1, n2, n3, o1, o2, o3 bool
		dsp, n1, o1 = nullableInt(o, "dispatched_at")
		pck, n2, o2 = nullableInt(o, "picked_up_at")
		dlv, n3, o3 = nullableInt(o, "delivered_at")
		if !(o1 && o2 && o3) {
			return bad("order %q has an invalid time", r.ID)
		}
		r.Dispatched, r.PickedUp, r.Delivered = dsp, pck, dlv
		if cnull {
			if r.Status != engine.Placed || !n1 || !n2 || !n3 {
				return bad("order %q: status and fields disagree", r.ID)
			}
		} else {
			c, ok := cid.(string)
			if !ok || !couriers[c] {
				return bad("order %q names an unknown courier", r.ID)
			}
			r.Courier = c
			want := map[int][3]bool{ // which of dispatched/picked_up/delivered are null
				engine.Dispatched: {false, true, true}, engine.PickedUp: {false, false, true},
				engine.Delivered: {false, false, false}}[r.Status]
			if r.Status == engine.Placed || want != [3]bool{n1, n2, n3} {
				return bad("order %q: status and fields disagree", r.ID)
			}
			if dsp < r.PlacedAt || (r.Status >= engine.PickedUp && (pck < r.ReadyAt || pck < dsp)) ||
				(r.Status == engine.Delivered && dlv < pck) {
				return bad("order %q has impossible times", r.ID)
			}
			if r.Status == engine.Dispatched || r.Status == engine.PickedUp {
				if active[c] {
					return bad("courier %q carries two orders", c)
				}
				active[c] = true
			} else {
				doneBy[c]++
			}
		}
		for _, t := range []int{r.PlacedAt, r.Dispatched, r.PickedUp, r.Delivered} {
			if t > pd.at {
				return bad("order %q is later than highest_at", r.ID)
			}
		}
		rr := r
		byID[r.ID] = &rr
		pd.orders = append(pd.orders, r)
	}
	for id, n := range delivered {
		if doneBy[id] != n {
			return bad("courier %q delivered_count disagrees with its orders", id)
		}
	}

	// ledger
	ll, ok := getList(m, "ledger")
	if !ok {
		return bad("ledger")
	}
	inLedger := map[string]bool{}
	for _, x := range ll {
		o, ok := x.(map[string]any)
		if !ok || !exact(o, "order_id", "courier_id", "restaurant_id", "price", "restaurant", "courier", "platform") {
			return bad("ledger entry")
		}
		id, _ := getStr(o, "order_id")
		r := byID[id]
		if r == nil || r.Status != engine.Delivered || inLedger[id] {
			return bad("ledger entry for %q", id)
		}
		inLedger[id] = true
		rest := rests[r.Rest]
		sr, sc, sp := engine.Split(r.Price, engine.Dist(rest.Loc, r.Drop))
		a, ok1 := getInt(o, "restaurant", 0, maxInt)
		b, ok2 := getInt(o, "courier", 0, maxInt)
		c, ok3 := getInt(o, "platform", 0, maxInt)
		p, ok4 := getInt(o, "price", 0, maxInt)
		cc, _ := getStr(o, "courier_id")
		rr, _ := getStr(o, "restaurant_id")
		if !(ok1 && ok2 && ok3 && ok4) || a != sr || b != sc || c != sp || p != r.Price || cc != r.Courier || rr != r.Rest {
			return bad("ledger entry for %q disagrees with its order", id)
		}
		pd.ledger = append(pd.ledger, id)
	}
	for id, r := range byID {
		if r.Status == engine.Delivered && !inLedger[id] {
			return bad("delivered order %q has no ledger entry", id)
		}
	}

	// idempotency records
	il, ok := getList(m, "idempotency")
	if !ok {
		return bad("idempotency")
	}
	for _, x := range il {
		o, ok := x.(map[string]any)
		if !ok || !exact(o, "scope", "key", "path", "fingerprint", "status", "response") {
			return bad("idempotency entry")
		}
		scope, ok1 := getStr(o, "scope")
		key, ok2 := getStr(o, "key")
		path, ok3 := getNonEmpty(o, "path")
		fp, ok4 := getNonEmpty(o, "fingerprint")
		st, ok5 := getInt(o, "status", 200, 599)
		resp, ok6 := o["response"].(map[string]any)
		if !(ok1 && ok2 && ok3 && ok4 && ok5 && ok6) {
			return bad("idempotency entry")
		}
		switch {
		case scope == "ops":
		case strings.HasPrefix(scope, "u:") && custs[scope[2:]]:
		case strings.HasPrefix(scope, "c:") && couriers[scope[2:]]:
		default:
			return bad("idempotency entry for unknown caller")
		}
		if n := len([]rune(key)); n < 1 || n > 200 {
			return bad("idempotency key length")
		}
		_ = resp
		pd.idem = append(pd.idem, &idemRec{Scope: scope, Key: key, Path: path, FP: fp, Status: st})
	}
	// keep each recorded response byte for byte
	var typed document
	if err := json.Unmarshal(raw, &typed); err != nil || len(typed.Idempotency) != len(pd.idem) {
		return bad("idempotency")
	}
	for i, r := range pd.idem {
		var buf bytes.Buffer
		if err := json.Compact(&buf, typed.Idempotency[i].Response); err != nil {
			return bad("idempotency response")
		}
		r.Body = buf.Bytes()
	}
	return pd, nil
}
