package api

// consolePage is the operations console served at GET /console. It is one self-contained
// document: its style and script are inline and it requests nothing from any other host. The
// day (summary, couriers, orders) is built only after the token has been accepted, so before
// that, and after a refused token, none of it is in the page at all.
const consolePage = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Dispatch console</title>
<style>
  :root { color-scheme: light; --ink:#1d2433; --muted:#5b6578; --line:#d9dee8; --bg:#f6f7fb; --card:#fff; --accent:#1f5eff; --bad:#b3261e; }
  * { box-sizing: border-box; }
  body { margin:0; font:15px/1.45 system-ui, -apple-system, "Segoe UI", Roboto, sans-serif; color:var(--ink); background:var(--bg); }
  header { background:var(--card); border-bottom:1px solid var(--line); padding:14px 20px; display:flex; flex-wrap:wrap; gap:12px; align-items:center; }
  h1 { font-size:18px; margin:0 12px 0 0; }
  .bar { display:flex; flex-wrap:wrap; gap:8px; align-items:center; }
  input[type=text], select { font:inherit; padding:7px 10px; border:1px solid var(--line); border-radius:6px; background:#fff; min-width:0; }
  input[type=text] { width:min(280px, 60vw); }
  button { font:inherit; padding:7px 14px; border:1px solid var(--accent); background:var(--accent); color:#fff; border-radius:6px; cursor:pointer; }
  button.secondary { background:#fff; color:var(--accent); }
  button:focus-visible, input:focus-visible, select:focus-visible { outline:3px solid #9db8ff; outline-offset:1px; }
  #err { margin:16px 20px 0; padding:10px 14px; border:1px solid var(--bad); background:#fdecea; color:var(--bad); border-radius:6px; }
  #err[hidden] { display:none; }
  main { padding:16px 20px 40px; display:grid; gap:18px; }
  section { background:var(--card); border:1px solid var(--line); border-radius:8px; padding:14px 16px; }
  h2 { font-size:15px; margin:0 0 10px; }
  .summary { display:grid; grid-template-columns:repeat(auto-fit, minmax(150px, 1fr)); gap:10px; }
  .stat { border:1px solid var(--line); border-radius:6px; padding:8px 10px; }
  .stat small { display:block; color:var(--muted); }
  .stat b { font-size:20px; font-variant-numeric:tabular-nums; }
  .rows { display:grid; gap:6px; }
  .row { display:grid; grid-template-columns:minmax(70px, 110px) minmax(90px, 120px) 60px 1fr; gap:10px; align-items:baseline; padding:6px 8px; border:1px solid var(--line); border-radius:6px; }
  .row.order { grid-template-columns:minmax(120px, 180px) minmax(90px, 130px) 1fr; }
  .row .id { font-weight:600; overflow-wrap:anywhere; }
  .row .route { color:var(--muted); overflow-wrap:anywhere; }
  .empty { color:var(--muted); }
  @media (max-width:640px) { .row, .row.order { grid-template-columns:1fr 1fr; } }
</style>
</head>
<body>
<header>
  <h1>Dispatch console</h1>
  <div class="bar">
    <label for="token" class="empty">Ops token</label>
    <input type="text" id="token" data-testid="console-token" autocomplete="off" spellcheck="false">
    <button type="button" id="open" data-testid="console-open">Open</button>
    <button type="button" id="refresh" class="secondary" data-testid="console-refresh">Refresh</button>
  </div>
</header>
<div id="err" role="alert" data-testid="console-error" hidden></div>
<main id="day"></main>
<script>
(function () {
  "use strict";
  var token = "";      // the token of the last successful open
  var filter = "";     // the order status filter
  var opened = false;
  var tokenInput = document.getElementById("token");
  var errBox = document.getElementById("err");
  var day = document.getElementById("day");
  var parts = null;    // the elements of the day, once it has been built

  function el(tag, attrs, text) {
    var e = document.createElement(tag);
    if (attrs) { Object.keys(attrs).forEach(function (k) { e.setAttribute(k, attrs[k]); }); }
    if (text !== undefined) { e.textContent = text; }
    return e;
  }

  function api(path) {
    return fetch(path, { headers: { "Authorization": "Bearer " + token } }).then(function (r) {
      if (!r.ok) { var err = new Error("status " + r.status); err.status = r.status; throw err; }
      return r.json();
    });
  }

  function clearDay() { day.textContent = ""; parts = null; }

  function showError(err) {
    clearDay();
    opened = false;
    errBox.textContent = (err && (err.status === 401 || err.status === 403))
      ? "The token is not the ops token."
      : "The day could not be read. Try again.";
    errBox.hidden = false;
  }

  function buildDay() {
    var summary = el("section");
    summary.appendChild(el("h2", null, "Summary"));
    var grid = el("div", { "class": "summary" });
    var names = [["at", "At (s)"], ["accepted", "Accepted"], ["delivered", "Delivered"], ["value", "Value"]];
    var s = {};
    names.forEach(function (n) {
      var box = el("div", { "class": "stat" });
      box.appendChild(el("small", null, n[1]));
      s[n[0]] = el("b", { "data-testid": "summary-" + n[0] });
      box.appendChild(s[n[0]]);
      grid.appendChild(box);
    });
    summary.appendChild(grid);

    var couriers = el("section");
    couriers.appendChild(el("h2", null, "Couriers"));
    var courierRows = el("div", { "class": "rows", "data-testid": "couriers" });
    couriers.appendChild(courierRows);

    var orders = el("section");
    orders.appendChild(el("h2", null, "Orders"));
    var sel = el("select", { "data-testid": "orders-status", "aria-label": "Order status" });
    [["", "Every order"], ["placed", "placed"], ["dispatched", "dispatched"], ["picked_up", "picked_up"], ["delivered", "delivered"]].forEach(function (o) {
      sel.appendChild(el("option", { value: o[0] }, o[1]));
    });
    sel.value = filter;
    sel.addEventListener("change", function () { filter = sel.value; load(); });
    orders.appendChild(sel);
    var orderRows = el("div", { "class": "rows", "data-testid": "orders", style: "margin-top:10px" });
    orders.appendChild(orderRows);

    day.appendChild(summary);
    day.appendChild(couriers);
    day.appendChild(orders);
    parts = { s: s, courierRows: courierRows, orderRows: orderRows, sel: sel };
  }

  function render(summary, couriers, orders) {
    if (!parts) { buildDay(); }
    ["at", "accepted", "delivered", "value"].forEach(function (k) { parts.s[k].textContent = String(summary[k]); });
    parts.courierRows.textContent = "";
    couriers.forEach(function (c) {
      var row = el("div", { "class": "row", "data-testid": "courier-" + c.courier_id });
      row.appendChild(el("span", { "class": "id" }, c.courier_id));
      row.appendChild(el("span", { "data-testid": "courier-" + c.courier_id + "-status" }, c.status));
      row.appendChild(el("span", { "data-testid": "courier-" + c.courier_id + "-load" }, c.order_ids.length + "/" + c.capacity));
      row.appendChild(el("span", { "class": "route", "data-testid": "courier-" + c.courier_id + "-route" },
        c.route.map(function (st) { return st.action + " " + st.order_id; }).join(" > ")));
      parts.courierRows.appendChild(row);
    });
    parts.orderRows.textContent = "";
    orders.forEach(function (o) {
      var row = el("div", { "class": "row order", "data-testid": "order-" + o.order_id });
      row.appendChild(el("span", { "class": "id" }, o.order_id));
      row.appendChild(el("span", { "data-testid": "order-" + o.order_id + "-status" }, o.status));
      row.appendChild(el("span", { "data-testid": "order-" + o.order_id + "-courier" }, o.courier_id === null ? "" : o.courier_id));
      parts.orderRows.appendChild(row);
    });
    parts.sel.value = filter;
  }

  function load() {
    var query = "/orders?limit=50" + (filter ? "&status=" + encodeURIComponent(filter) : "");
    return Promise.all([api("/summary"), api("/couriers"), api(query)]).then(function (r) {
      errBox.hidden = true;
      opened = true;
      render(r[0], r[1].couriers, r[2].orders);
    }, showError);
  }

  document.getElementById("open").addEventListener("click", function () {
    token = tokenInput.value;
    load();
  });
  document.getElementById("refresh").addEventListener("click", function () {
    if (!opened) { token = tokenInput.value; }
    load();
  });
  tokenInput.addEventListener("keydown", function (e) {
    if (e.key === "Enter") { token = tokenInput.value; load(); }
  });
})();
</script>
</body>
</html>
`
