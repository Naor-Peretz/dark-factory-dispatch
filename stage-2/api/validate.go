package api

import (
	"bytes"
	"encoding/json"
	"io"
	"strconv"

	"dispatch/engine"
)

// Strict decoding of request bodies. Bodies are decoded into generic values and checked
// field by field, so that a field of the wrong type, a missing field, an extra field (at any
// depth) and a key spelled in another case are all refused.

const maxInt = 1 << 50 // times and ids in a day are far below this

// parseJSON decodes exactly one JSON value.
func parseJSON(raw []byte) (any, bool) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, false
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, false
	}
	return v, true
}

func parseObject(raw []byte) (map[string]any, bool) {
	v, ok := parseJSON(raw)
	if !ok {
		return nil, false
	}
	m, ok := v.(map[string]any)
	return m, ok
}

// exact reports whether m has exactly the given keys.
func exact(m map[string]any, keys ...string) bool {
	if len(m) != len(keys) {
		return false
	}
	for _, k := range keys {
		if _, ok := m[k]; !ok {
			return false
		}
	}
	return true
}

func getInt(m map[string]any, k string, lo, hi int) (int, bool) {
	n, ok := m[k].(json.Number)
	if !ok {
		return 0, false
	}
	s := string(n)
	for i, c := range s {
		if c < '0' || c > '9' {
			if !(i == 0 && c == '-' && len(s) > 1) {
				return 0, false
			}
		}
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil || v < int64(lo) || v > int64(hi) {
		return 0, false
	}
	return int(v), true
}

func getStr(m map[string]any, k string) (string, bool) {
	s, ok := m[k].(string)
	return s, ok
}

func getNonEmpty(m map[string]any, k string) (string, bool) {
	s, ok := m[k].(string)
	return s, ok && s != ""
}

func getLoc(m map[string]any, k string) (engine.Loc, bool) {
	o, ok := m[k].(map[string]any)
	if !ok || !exact(o, "x", "y") {
		return engine.Loc{}, false
	}
	x, ok1 := getInt(o, "x", 0, 399)
	y, ok2 := getInt(o, "y", 0, 399)
	return engine.Loc{X: x, Y: y}, ok1 && ok2
}

func getList(m map[string]any, k string) ([]any, bool) {
	l, ok := m[k].([]any)
	return l, ok
}

// parseConfig validates a reset body.
func parseConfig(m map[string]any) (engine.Config, bool) {
	var cfg engine.Config
	if !exact(m, "restaurants", "couriers", "customers", "ops_token") {
		return cfg, false
	}
	tokens := map[string]bool{}
	newToken := func(t string) bool {
		if t == "" || tokens[t] {
			return false
		}
		tokens[t] = true
		return true
	}
	rs, ok := getList(m, "restaurants")
	if !ok {
		return cfg, false
	}
	seen := map[string]bool{}
	for _, x := range rs {
		o, ok := x.(map[string]any)
		if !ok || !exact(o, "restaurant_id", "location", "prep_seconds") {
			return cfg, false
		}
		id, ok1 := getNonEmpty(o, "restaurant_id")
		loc, ok2 := getLoc(o, "location")
		prep, ok3 := getInt(o, "prep_seconds", 0, 1_000_000)
		if !ok1 || !ok2 || !ok3 || seen[id] {
			return cfg, false
		}
		seen[id] = true
		cfg.Restaurants = append(cfg.Restaurants, engine.RestCfg{ID: id, Loc: loc, Prep: prep})
	}
	cs, ok := getList(m, "couriers")
	if !ok {
		return cfg, false
	}
	seen = map[string]bool{}
	for _, x := range cs {
		o, ok := x.(map[string]any)
		if !ok {
			return cfg, false
		}
		// capacity is optional (default 1); a courier object may carry no other field
		capacity := 1
		if _, has := o["capacity"]; has {
			if !exact(o, "courier_id", "location", "token", "capacity") {
				return cfg, false
			}
			var okc bool
			if capacity, okc = getInt(o, "capacity", 1, engine.MaxCapacity); !okc {
				return cfg, false
			}
		} else if !exact(o, "courier_id", "location", "token") {
			return cfg, false
		}
		id, ok1 := getNonEmpty(o, "courier_id")
		loc, ok2 := getLoc(o, "location")
		tok, ok3 := getNonEmpty(o, "token")
		if !ok1 || !ok2 || !ok3 || seen[id] || !newToken(tok) {
			return cfg, false
		}
		seen[id] = true
		cfg.Couriers = append(cfg.Couriers, engine.CourierCfg{ID: id, Loc: loc, Token: tok, Cap: capacity})
	}
	us, ok := getList(m, "customers")
	if !ok {
		return cfg, false
	}
	seen = map[string]bool{}
	for _, x := range us {
		o, ok := x.(map[string]any)
		if !ok || !exact(o, "customer_id", "token") {
			return cfg, false
		}
		id, ok1 := getNonEmpty(o, "customer_id")
		tok, ok2 := getNonEmpty(o, "token")
		if !ok1 || !ok2 || seen[id] || !newToken(tok) {
			return cfg, false
		}
		seen[id] = true
		cfg.Customers = append(cfg.Customers, engine.CustomerCfg{ID: id, Token: tok})
	}
	ops, ok := getNonEmpty(m, "ops_token")
	if !ok || !newToken(ops) {
		return cfg, false
	}
	cfg.OpsToken = ops
	return cfg, true
}
