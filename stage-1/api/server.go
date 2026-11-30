// Package api is the HTTP face of the Dispatch service: authentication, strict validation,
// idempotency, durability (a journal fsynced before any answer) and state transfer.
package api

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"dispatch/engine"
)

type principal struct {
	kind byte // 'u' customer, 'c' courier, 'o' ops
	id   string
}

func (p principal) scope() string {
	if p.kind == 'o' {
		return "ops"
	}
	return string(p.kind) + ":" + p.id
}

type idemRec struct {
	Scope  string          `json:"s"`
	Key    string          `json:"k"`
	Path   string          `json:"p"`
	FP     string          `json:"f"`
	Status int             `json:"c"`
	Body   json.RawMessage `json:"b"`
}

// Server holds the whole service state behind one lock.
type Server struct {
	mu     sync.Mutex
	j      *Journal
	e      *engine.Engine
	tokens map[string]principal
	idem   map[string]*idemRec
	gen    int
}

// New creates a server over journal j and replays recs into it.
func New(j *Journal, recs [][]byte, pol engine.Policy) (*Server, error) {
	s := &Server{j: j, e: engine.New(pol), tokens: map[string]principal{}, idem: map[string]*idemRec{}}
	for i, r := range recs {
		if err := s.replay(r); err != nil {
			return nil, fmt.Errorf("journal record %d: %w", i+1, err)
		}
	}
	s.e.Settle()
	return s, nil
}

type opRecord struct {
	T  string          `json:"t"`
	M  int             `json:"m,omitempty"`
	Fx []engine.Effect `json:"fx,omitempty"`
	I  *idemRec        `json:"i,omitempty"`
	// reset
	Gen int             `json:"gen,omitempty"`
	Cfg json.RawMessage `json:"cfg,omitempty"`
	// import
	Doc json.RawMessage `json:"doc,omitempty"`
}

func (s *Server) replay(raw []byte) error {
	var r opRecord
	if err := json.Unmarshal(raw, &r); err != nil {
		return err
	}
	switch r.T {
	case "reset":
		m, ok := parseObject(r.Cfg)
		if !ok {
			return fmt.Errorf("bad reset record")
		}
		cfg, ok := parseConfig(m)
		if !ok {
			return fmt.Errorf("bad reset config")
		}
		s.applyReset(cfg, r.Gen)
	case "import":
		if err := s.applyImport(r.Doc); err != nil {
			return err
		}
	case "op":
		for _, f := range r.Fx {
			if err := s.e.Apply(f); err != nil {
				return err
			}
		}
		if r.M > s.e.MaxAt {
			s.e.MaxAt = r.M
		}
		if r.I != nil {
			s.idem[r.I.Scope+"\x00"+r.I.Key] = r.I
		}
	default:
		return fmt.Errorf("unknown record type %q", r.T)
	}
	return nil
}

func (s *Server) applyReset(cfg engine.Config, gen int) {
	s.gen = gen
	s.e.Reset(cfg, gen)
	s.rebuildTokens()
	s.idem = map[string]*idemRec{}
}

func (s *Server) rebuildTokens() {
	cfg := s.e.Cfg
	s.tokens = make(map[string]principal, len(cfg.Couriers)+len(cfg.Customers)+1)
	for _, c := range cfg.Couriers {
		s.tokens[c.Token] = principal{'c', c.ID}
	}
	for _, c := range cfg.Customers {
		s.tokens[c.Token] = principal{'u', c.ID}
	}
	s.tokens[cfg.OpsToken] = principal{'o', ""}
}

// ---- HTTP ----

type result struct {
	status int
	body   []byte
}

func errRes(status int, code, msg string) result {
	b, _ := json.Marshal(map[string]any{"error": map[string]string{"code": code, "message": msg}})
	return result{status, b}
}

func jsonRes(status int, v any) result {
	b, err := json.Marshal(v)
	if err != nil {
		log.Printf("marshal: %v", err)
		return errRes(500, "internal", "internal error")
	}
	return result{status, b}
}

var (
	errUnauth    = errRes(401, "unauthenticated", "missing or unknown bearer token")
	errForbidden = errRes(403, "forbidden", "this caller may not do that")
	errNotFound  = errRes(404, "not_found", "no such resource")
	errStale     = errRes(409, "stale_time", "at is lower than the highest accepted at")
)

func invalid(msg string) result { return errRes(422, "validation_failed", msg) }

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	limit := int64(1 << 20)
	if r.URL.Path == "/_test/import" {
		limit = 512 << 20
	}
	var body []byte
	if r.Method == http.MethodPost {
		var err error
		body, err = io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
		if err != nil {
			write(w, invalid("unreadable or oversized body"))
			return
		}
	}
	s.mu.Lock()
	res := s.route(r, body)
	seq := s.j.Appended()
	s.mu.Unlock()
	// Nothing is answered that is not on disk: the answer may depend on any record so far.
	if err := s.j.Wait(seq); err != nil {
		log.Fatalf("fatal: %v", err)
	}
	write(w, res)
}

func write(w http.ResponseWriter, res result) {
	w.Header().Set("Content-Type", "application/json")
	if res.status == http.StatusNoContent {
		w.WriteHeader(res.status)
		return
	}
	w.WriteHeader(res.status)
	w.Write(res.body)
}

func (s *Server) auth(r *http.Request) (principal, bool) {
	h := r.Header.Get("Authorization")
	const pre = "Bearer "
	if len(h) <= len(pre) || !strings.EqualFold(h[:len(pre)], pre) {
		return principal{}, false
	}
	p, ok := s.tokens[strings.TrimSpace(h[len(pre):])]
	return p, ok
}

func (s *Server) route(r *http.Request, body []byte) result {
	path := r.URL.Path
	m := r.Method
	allow := func(methods ...string) bool {
		for _, x := range methods {
			if m == x {
				return true
			}
		}
		return false
	}
	notAllowed := errRes(405, "method_not_allowed", "method not allowed")
	switch {
	case path == "/health":
		if !allow("GET", "HEAD") {
			return notAllowed
		}
		return result{200, []byte(`{"status":"ok"}`)}
	case path == "/_test/reset":
		if m != "POST" {
			return notAllowed
		}
		return s.reset(body)
	case path == "/_test/export":
		if m != "GET" {
			return notAllowed
		}
		return s.export()
	case path == "/_test/import":
		if m != "POST" {
			return notAllowed
		}
		return s.importDoc(body)
	case path == "/orders":
		switch m {
		case "POST":
			return s.placeOrder(r, body)
		case "GET":
			return s.listOrders(r)
		}
		return notAllowed
	case strings.HasPrefix(path, "/orders/"):
		id := path[len("/orders/"):]
		if id == "" || strings.Contains(id, "/") {
			return errNotFound
		}
		if m != "GET" {
			return notAllowed
		}
		return s.getOrder(r, id)
	case path == "/ticks":
		if m != "POST" {
			return notAllowed
		}
		return s.tick(r, body)
	case path == "/summary":
		if m != "GET" {
			return notAllowed
		}
		return s.summary(r)
	case path == "/ledger":
		if m != "GET" {
			return notAllowed
		}
		return s.ledger(r)
	case strings.HasPrefix(path, "/couriers/"):
		rest := path[len("/couriers/"):]
		if i := strings.Index(rest, "/"); i >= 0 {
			if rest[i:] != "/reports" || i == 0 {
				return errNotFound
			}
			if m != "POST" {
				return notAllowed
			}
			return s.report(r, rest[:i], body)
		}
		if rest == "" {
			return errNotFound
		}
		if m != "GET" {
			return notAllowed
		}
		return s.getCourier(r, rest)
	}
	return errNotFound
}

// ---- state transfer and reset ----

func (s *Server) reset(body []byte) result {
	m, ok := parseObject(body)
	if !ok {
		return invalid("body must be a JSON object")
	}
	cfg, ok := parseConfig(m)
	if !ok {
		return invalid("invalid reset body")
	}
	s.applyReset(cfg, s.gen+1)
	rec, _ := json.Marshal(opRecord{T: "reset", Gen: s.gen, Cfg: json.RawMessage(compactJSON(body))})
	s.j.Append(rec)
	return result{204, nil}
}

// compactJSON re-encodes a body that has already been validated as one compact line.
func compactJSON(b []byte) []byte {
	v, ok := parseJSON(b)
	if !ok {
		return []byte("null")
	}
	out, _ := json.Marshal(v)
	return out
}

// ---- helpers for the three mutating requests ----

// checkKey validates the Idempotency-Key header.
func checkKey(r *http.Request) (string, bool) {
	k := r.Header.Get("Idempotency-Key")
	n := utf8.RuneCountInString(k)
	return k, n >= 1 && n <= 200
}

// replayOrReuse handles a repeated key: it returns the stored answer, or a key-reuse refusal.
func (s *Server) replayOrReuse(p principal, key, path, fp string) (result, bool) {
	rec := s.idem[p.scope()+"\x00"+key]
	if rec == nil {
		return result{}, false
	}
	if rec.Path != path || rec.FP != fp {
		return errRes(409, "idempotency_key_reuse", "this Idempotency-Key was used for a different request"), true
	}
	return result{rec.Status, rec.Body}, true
}

// finish records a completed answer for its key and journals the changes behind it.
func (s *Server) finish(p principal, key, path, fp string, res result, at int) result {
	rec := &idemRec{Scope: p.scope(), Key: key, Path: path, FP: fp, Status: res.status, Body: res.body}
	s.idem[rec.Scope+"\x00"+key] = rec
	if res.status < 300 && at > s.e.MaxAt {
		s.e.MaxAt = at
	}
	out, err := json.Marshal(opRecord{T: "op", M: s.e.MaxAt, Fx: s.e.TakeEffects(), I: rec})
	if err != nil {
		log.Fatalf("fatal: cannot encode journal record: %v", err)
	}
	s.j.Append(oneLine(out))
	return res
}

type locJSON = engine.Loc

type orderJSON struct {
	OrderID      string  `json:"order_id"`
	CustomerID   string  `json:"customer_id"`
	RestaurantID string  `json:"restaurant_id"`
	Dropoff      locJSON `json:"dropoff"`
	Price        int     `json:"price"`
	Status       string  `json:"status"`
	PlacedAt     int     `json:"placed_at"`
	ReadyAt      int     `json:"ready_at"`
	PromisedBy   int     `json:"promised_by"`
	CourierID    *string `json:"courier_id"`
	DispatchedAt *int    `json:"dispatched_at"`
	PickedUpAt   *int    `json:"picked_up_at"`
	DeliveredAt  *int    `json:"delivered_at"`
}

func orderView(o *engine.Order) orderJSON {
	v := orderJSON{OrderID: o.ID, CustomerID: o.Customer, RestaurantID: o.Rest.ID, Dropoff: o.Drop,
		Price: o.Price, Status: engine.StatusName(o.Status), PlacedAt: o.PlacedAt,
		ReadyAt: o.ReadyAt, PromisedBy: o.PromisedBy}
	if o.Courier != nil {
		id := o.Courier.ID
		v.CourierID = &id
	}
	opt := func(x int) *int {
		if x < 0 {
			return nil
		}
		y := x
		return &y
	}
	v.DispatchedAt, v.PickedUpAt, v.DeliveredAt = opt(o.Dispatched), opt(o.PickedUp), opt(o.DeliveredA)
	return v
}

type courierJSON struct {
	CourierID      string  `json:"courier_id"`
	Status         string  `json:"status"`
	Location       locJSON `json:"location"`
	OrderID        *string `json:"order_id"`
	DeliveredCount int     `json:"delivered_count"`
}

func courierView(c *engine.Courier) courierJSON {
	v := courierJSON{CourierID: c.ID, Status: c.Status(), Location: c.Loc, DeliveredCount: c.Delivered}
	if c.Order != nil {
		id := c.Order.ID
		v.OrderID = &id
	}
	return v
}

type dispatchJSON struct {
	CourierID string `json:"courier_id"`
	OrderID   string `json:"order_id"`
}

func dispatchViews(pairs []engine.Pair) []dispatchJSON {
	out := make([]dispatchJSON, 0, len(pairs))
	for _, p := range pairs {
		out = append(out, dispatchJSON{p.Courier.ID, p.Order.ID})
	}
	return out
}

// ---- POST /orders ----

func (s *Server) placeOrder(r *http.Request, raw []byte) result {
	p, ok := s.auth(r)
	if !ok {
		return errUnauth
	}
	if p.kind != 'u' {
		return errForbidden
	}
	m, ok := parseObject(raw)
	if !ok || !exact(m, "restaurant_id", "dropoff", "price", "at") {
		return invalid("body must be an object with restaurant_id, dropoff, price and at")
	}
	rid, ok1 := getStr(m, "restaurant_id")
	drop, ok2 := getLoc(m, "dropoff")
	price, ok3 := getInt(m, "price", 1000, 100000)
	at, ok4 := getInt(m, "at", 0, maxInt)
	if !ok1 || !ok2 || !ok3 || !ok4 {
		return invalid("restaurant_id must be a string, dropoff a location in 0..399, price an integer in 1000..100000 and at an integer >= 0")
	}
	rest := s.e.Rests[rid]
	if rest == nil {
		return invalid("unknown restaurant_id")
	}
	key, ok := checkKey(r)
	if !ok {
		return invalid("Idempotency-Key must be 1 to 200 characters")
	}
	fp := fmt.Sprintf("o|%s|%d|%d|%d|%d", rid, drop.X, drop.Y, price, at)
	if res, hit := s.replayOrReuse(p, key, r.URL.Path, fp); hit {
		return res
	}
	if at < s.e.MaxAt {
		return s.finish(p, key, r.URL.Path, fp, errStale, at)
	}
	o, disp, accepted := s.e.Place(p.id, rest, drop, price, at)
	if !accepted {
		return s.finish(p, key, r.URL.Path, fp, errRes(409, "no_capacity", "the order cannot be delivered in time"), at)
	}
	res := jsonRes(201, map[string]any{"order": orderView(o), "dispatches": dispatchViews(disp)})
	return s.finish(p, key, r.URL.Path, fp, res, at)
}

// ---- POST /couriers/{id}/reports ----

func (s *Server) report(r *http.Request, id string, raw []byte) result {
	p, ok := s.auth(r)
	if !ok {
		return errUnauth
	}
	if p.kind != 'c' || p.id != id {
		return errForbidden
	}
	c := s.e.CourierByID[id]
	if c == nil {
		return errNotFound
	}
	m, ok := parseObject(raw)
	if !ok || !exact(m, "event", "order_id", "at") {
		return invalid("body must be an object with event, order_id and at")
	}
	event, ok1 := getStr(m, "event")
	orderID, ok2 := getStr(m, "order_id")
	at, ok3 := getInt(m, "at", 0, maxInt)
	if !ok1 || !ok2 || !ok3 || (event != "picked_up" && event != "delivered") {
		return invalid("event must be picked_up or delivered, order_id a string and at an integer >= 0")
	}
	key, ok := checkKey(r)
	if !ok {
		return invalid("Idempotency-Key must be 1 to 200 characters")
	}
	fp := fmt.Sprintf("r|%s|%s|%d", event, orderID, at)
	if res, hit := s.replayOrReuse(p, key, r.URL.Path, fp); hit {
		return res
	}
	if at < s.e.MaxAt {
		return s.finish(p, key, r.URL.Path, fp, errStale, at)
	}
	code, disp := s.e.Report(c, event, orderID, at)
	if code != "" {
		msgs := map[string]string{
			engine.ErrWrongOrder: "order_id is not this courier's current order",
			engine.ErrWrongState: "the courier is not in the state this event needs",
			engine.ErrNotReady:   "the order is not ready yet",
		}
		return s.finish(p, key, r.URL.Path, fp, errRes(409, code, msgs[code]), at)
	}
	res := jsonRes(200, map[string]any{"courier": courierView(c), "dispatches": dispatchViews(disp)})
	return s.finish(p, key, r.URL.Path, fp, res, at)
}

// ---- POST /ticks ----

func (s *Server) tick(r *http.Request, raw []byte) result {
	p, ok := s.auth(r)
	if !ok {
		return errUnauth
	}
	if p.kind != 'o' {
		return errForbidden
	}
	m, ok := parseObject(raw)
	if !ok || !exact(m, "at") {
		return invalid("body must be an object with at")
	}
	at, ok := getInt(m, "at", 0, maxInt)
	if !ok {
		return invalid("at must be an integer >= 0")
	}
	key, ok := checkKey(r)
	if !ok {
		return invalid("Idempotency-Key must be 1 to 200 characters")
	}
	fp := fmt.Sprintf("t|%d", at)
	if res, hit := s.replayOrReuse(p, key, r.URL.Path, fp); hit {
		return res
	}
	if at < s.e.MaxAt {
		return s.finish(p, key, r.URL.Path, fp, errStale, at)
	}
	disp := s.e.Tick(at)
	res := jsonRes(200, map[string]any{"dispatches": dispatchViews(disp)})
	return s.finish(p, key, r.URL.Path, fp, res, at)
}

// ---- reads ----

func (s *Server) getOrder(r *http.Request, id string) result {
	p, ok := s.auth(r)
	if !ok {
		return errUnauth
	}
	if p.kind == 'c' {
		return errForbidden
	}
	o := s.e.OrderByID[id]
	if o == nil || (p.kind == 'u' && o.Customer != p.id) {
		return errNotFound
	}
	return jsonRes(200, orderView(o))
}

func (s *Server) getCourier(r *http.Request, id string) result {
	p, ok := s.auth(r)
	if !ok {
		return errUnauth
	}
	if p.kind == 'u' || (p.kind == 'c' && p.id != id) {
		return errForbidden
	}
	c := s.e.CourierByID[id]
	if c == nil {
		return errNotFound
	}
	return jsonRes(200, courierView(c))
}

// pageParams validates limit, after and (optionally) status. It returns the page size and
// the position to start from.
func pageParams(r *http.Request, known func(string) (int, bool), withStatus bool) (limit, from int, status int, bad string) {
	q := r.URL.Query()
	limit, status = 50, -1
	if v, ok := q["limit"]; ok {
		n, err := strconv.Atoi(v[0])
		if err != nil || n < 1 || n > 200 || strings.ContainsAny(v[0], "+ ") {
			return 0, 0, 0, "limit must be an integer from 1 to 200"
		}
		limit = n
	}
	if v, ok := q["status"]; ok && withStatus {
		switch v[0] {
		case "placed":
			status = engine.Placed
		case "dispatched":
			status = engine.Dispatched
		case "picked_up":
			status = engine.PickedUp
		case "delivered":
			status = engine.Delivered
		default:
			return 0, 0, 0, "unknown status"
		}
	}
	if v, ok := q["after"]; ok {
		i, ok := known(v[0])
		if !ok {
			return 0, 0, 0, "after is not a known order"
		}
		from = i + 1
	}
	return limit, from, status, ""
}

func (s *Server) listOrders(r *http.Request) result {
	p, ok := s.auth(r)
	if !ok {
		return errUnauth
	}
	if p.kind != 'o' {
		return errForbidden
	}
	limit, from, status, bad := pageParams(r, func(id string) (int, bool) {
		i, ok := s.e.OrderPos[id]
		return i, ok
	}, true)
	if bad != "" {
		return invalid(bad)
	}
	out := make([]orderJSON, 0, limit)
	more := false
	for i := from; i < len(s.e.Orders); i++ {
		o := s.e.Orders[i]
		if status >= 0 && o.Status != status {
			continue
		}
		if len(out) == limit {
			more = true
			break
		}
		out = append(out, orderView(o))
	}
	return jsonRes(200, map[string]any{"orders": out, "has_more": more})
}

type ledgerJSON struct {
	OrderID      string `json:"order_id"`
	CourierID    string `json:"courier_id"`
	RestaurantID string `json:"restaurant_id"`
	Price        int    `json:"price"`
	Restaurant   int    `json:"restaurant"`
	Courier      int    `json:"courier"`
	Platform     int    `json:"platform"`
}

func ledgerView(l *engine.LedgerEntry) ledgerJSON {
	return ledgerJSON{l.Order.ID, l.Courier.ID, l.Order.Rest.ID, l.Order.Price, l.Restaurant, l.CourierPay, l.Platform}
}

func (s *Server) ledger(r *http.Request) result {
	p, ok := s.auth(r)
	if !ok {
		return errUnauth
	}
	if p.kind != 'o' {
		return errForbidden
	}
	limit, from, _, bad := pageParams(r, func(id string) (int, bool) {
		i, ok := s.e.LedgerPos[id]
		return i, ok
	}, false)
	if bad != "" {
		return invalid(strings.Replace(bad, "known order", "known ledger entry", 1))
	}
	out := make([]ledgerJSON, 0, limit)
	end := from + limit
	if end > len(s.e.Ledger) {
		end = len(s.e.Ledger)
	}
	for i := from; i < end; i++ {
		out = append(out, ledgerView(s.e.Ledger[i]))
	}
	return jsonRes(200, map[string]any{"entries": out, "has_more": end < len(s.e.Ledger)})
}

func (s *Server) summary(r *http.Request) result {
	p, ok := s.auth(r)
	if !ok {
		return errUnauth
	}
	if p.kind != 'o' {
		return errForbidden
	}
	sm := s.e.Summarize()
	return jsonRes(200, map[string]int{"at": sm.At, "accepted": sm.Accepted, "delivered": sm.Delivered,
		"value": sm.Value, "restaurant_total": sm.RestaurantTotal, "courier_total": sm.CourierTotal,
		"platform_total": sm.PlatformTotal})
}
