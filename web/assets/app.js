/* Fertilizer DBT PoS Reconciler — the local interface.
 *
 * Every rule lives in the Go package behind /api. This file reads the answers
 * and draws them; it works nothing out for itself, so there is no second copy
 * of the reconciliation to drift out of step with the tested one.
 *
 * Everything is built with createElement and textContent, never innerHTML: a
 * supplier name or a batch number is whatever was in the dealer's file. */
(function () {
  "use strict";

  /* ---------- helpers ---------- */

  function el(tag, className, text) {
    var node = document.createElement(tag);
    if (className) node.className = className;
    if (text !== undefined && text !== null) node.textContent = String(text);
    return node;
  }
  function clear(node) { while (node.firstChild) node.removeChild(node.firstChild); }
  function byId(id) { return document.getElementById(id); }

  function flash(message, level) {
    var box = byId("flash");
    box.textContent = message || "";
    if (level) box.setAttribute("data-level", level); else box.removeAttribute("data-level");
    box.hidden = !message;
  }

  function api(method, path, body, contentType) {
    var options = { method: method, headers: {} };
    if (body !== undefined) {
      options.headers["Content-Type"] = contentType || "application/json";
      options.body = contentType ? body : JSON.stringify(body);
    }
    return fetch(path, options).then(function (response) {
      return response.json().then(function (payload) {
        if (!response.ok) throw new Error((payload && payload.error) || ("the tool returned " + response.status));
        return payload;
      });
    });
  }
  function fail(err) { flash(err && err.message ? err.message : String(err), "bad"); }

  // Whole kilograms with thousands separators, as the Go side writes them.
  function kg(v) {
    var sign = v < 0 ? "-" : "";
    var s = String(Math.abs(v)).replace(/\B(?=(\d{3})+(?!\d))/g, ",");
    return sign + s;
  }
  function bags(v, bagKg) {
    if (!bagKg) return "";
    var a = Math.abs(v), sign = v < 0 ? "-" : "";
    var whole = Math.floor(a / bagKg), rest = a % bagKg;
    return sign + whole + " bags" + (rest ? " + " + rest + " kg" : "");
  }
  function qtyCell(v, bagKg, extraClass) {
    var td = el("td", "num" + (v < 0 ? " neg" : "") + (extraClass ? " " + extraClass : ""), kg(v));
    var b = bags(v, bagKg);
    if (b) td.appendChild(el("span", "sub2", b));
    return td;
  }

  /* ---------- state ---------- */

  var state = null;
  var result = null;
  var sevFilter = "all";

  function bagOf(code) {
    var list = (state && state.products) || [];
    for (var i = 0; i < list.length; i++) if (list[i].code === code) return list[i].bagKg;
    return 0;
  }

  function refresh() {
    return Promise.all([api("GET", "api/state"), api("GET", "api/reconcile")]).then(function (both) {
      state = both[0];
      result = both[1];
      drawState();
      drawRecon();
      drawExceptions();
      drawRegister();
    });
  }

  /* ---------- drawing ---------- */

  function drawState() {
    byId("data-file").textContent = state.dataFile;
    byId("data-file-full").textContent = "Data file: " + state.dataFile;
    byId("s-name").value = state.dealer.name || "";
    byId("s-auth").value = state.dealer.authorisation || "";
    byId("s-place").value = state.dealer.place || "";
    byId("s-from").value = state.from || "";
    byId("s-to").value = state.to || "";
    byId("s-cap").value = state.params.maxBagsPerSale || 0;
    byId("s-tol").value = state.params.toleranceKg || 0;
    byId("s-products").value = state.productsCsv;
    byId("s-oforms").value = state.oformsCsv;

    var labels = { opening: "Opening stock lines", receipts: "Receipts", sales: "PoS sale lines", posstock: "PoS stock figures", physical: "Physical count lines" };
    var body = byId("rows-table").querySelector("tbody");
    clear(body);
    Object.keys(labels).forEach(function (k) {
      var tr = el("tr");
      tr.appendChild(el("td", "", labels[k]));
      tr.appendChild(el("td", "num", state.rows[k] || 0));
      var td = el("td", "num");
      if (state.rows[k]) {
        var b = el("button", "btn ghost small", "Clear");
        b.type = "button";
        b.setAttribute("aria-label", "Clear " + labels[k]);
        b.addEventListener("click", function () { clearKind(k); });
        td.appendChild(b);
      }
      tr.appendChild(td);
      body.appendChild(tr);
    });
  }

  function statusChip(status) {
    var map = { ok: ["green", "matches"], drift: ["amber", "drift"], negative: ["red", "negative"] };
    var m = map[status] || ["", status];
    return el("span", "chip " + m[0], m[1]);
  }

  function drawRecon() {
    byId("period-line").textContent = result.from
      ? "Period " + result.from + " to " + result.to + ". Quantities in kg."
      : "No period yet.";
    var counts = byId("counts");
    clear(counts);
    [["red", result.counts.high, "High"], ["amber", result.counts.medium, "Medium"], ["", result.counts.low, "Low"], [result.clean ? "green" : "", result.products.length, "Products"]]
      .forEach(function (c) {
        var box = el("div", "c " + c[0]);
        box.appendChild(el("div", "n", c[1]));
        box.appendChild(el("div", "l", c[2]));
        counts.appendChild(box);
      });

    var body = byId("product-table").querySelector("tbody");
    clear(body);
    result.products.forEach(function (p) {
      var tr = el("tr", p.status === "negative" ? "bad" : "");
      var st = el("td");
      st.appendChild(statusChip(p.status));
      tr.appendChild(st);
      var name = el("td", "", p.name);
      name.appendChild(el("span", "sub2", p.product));
      tr.appendChild(name);
      tr.appendChild(qtyCell(p.openingKg, p.bagKg));
      tr.appendChild(qtyCell(p.receivedKg, p.bagKg));
      tr.appendChild(qtyCell(p.soldKg, p.bagKg));
      tr.appendChild(qtyCell(p.closingKg, p.bagKg));
      var pos = qtyCell(p.hasReported ? p.reportedClosingKg : p.posClosingKg, p.bagKg);
      pos.appendChild(el("span", "sub2", p.hasReported ? "as reported" : "worked out"));
      tr.appendChild(pos);
      tr.appendChild(qtyCell(p.gapKg, p.bagKg, p.gapKg !== 0 ? "neg" : ""));
      if (p.hasPhysical) {
        var ph = qtyCell(p.physicalKg, p.bagKg);
        if (p.varianceKg !== 0) ph.appendChild(el("span", "sub2 neg", (p.varianceKg > 0 ? "+" : "") + kg(p.varianceKg)));
        tr.appendChild(ph);
      } else {
        tr.appendChild(el("td", "num", "—"));
      }
      body.appendChild(tr);
    });
    byId("recon-empty").hidden = result.products.length > 0;

    var bbody = byId("batch-table").querySelector("tbody");
    clear(bbody);
    result.batches.forEach(function (b) {
      var bag = bagOf(b.product);
      var tr = el("tr", b.lowestKg < 0 ? "bad" : "");
      tr.appendChild(el("td", "", b.product));
      tr.appendChild(el("td", "", b.batch || "(no batch)"));
      tr.appendChild(qtyCell(b.openingKg, bag));
      tr.appendChild(qtyCell(b.receivedKg, bag));
      tr.appendChild(qtyCell(b.soldKg, bag));
      tr.appendChild(qtyCell(b.closingKg, bag));
      if (b.lowestKg < 0) {
        var low = qtyCell(b.lowestKg, bag);
        low.appendChild(el("span", "sub2", "on " + b.lowestDate));
        tr.appendChild(low);
      } else {
        tr.appendChild(el("td", "num", "—"));
      }
      tr.appendChild(b.hasPhysical ? qtyCell(b.physicalKg, bag) : el("td", "num", "—"));
      tr.appendChild(b.hasPhysical ? qtyCell(b.varianceKg, bag, b.varianceKg !== 0 ? "neg" : "") : el("td", "num", "—"));
      bbody.appendChild(tr);
    });
  }

  function drawExceptions() {
    var list = byId("exceptions");
    clear(list);
    var shown = 0;
    result.exceptions.forEach(function (e) {
      if (sevFilter !== "all" && e.severity !== sevFilter) return;
      shown++;
      var li = el("li", e.severity);
      var head = el("div", "head");
      head.appendChild(el("span", "chip " + e.severity, e.severity));
      head.appendChild(el("span", "code", e.code));
      head.appendChild(el("span", "", [e.date, e.product, e.batch ? "batch " + e.batch : "", e.ref].filter(Boolean).join(" · ")));
      li.appendChild(head);
      li.appendChild(el("p", "msg", e.message));
      list.appendChild(li);
    });
    byId("ex-empty").hidden = shown > 0;
    byId("ex-empty").textContent = result.exceptions.length === 0
      ? "No exceptions. The register and the PoS agree on everything you imported."
      : "Nothing at this level.";
  }

  function drawRegister() {
    var select = byId("reg-product");
    var keep = select.value;
    clear(select);
    result.products.forEach(function (p) {
      var o = el("option", "", p.name + " (" + p.product + ")");
      o.value = p.product;
      select.appendChild(o);
    });
    if (keep) select.value = keep;
    if (!select.value && result.products.length) select.value = result.products[0].product;

    var body = byId("register-table").querySelector("tbody");
    clear(body);
    var code = select.value;
    var product = null;
    result.products.forEach(function (p) { if (p.product === code) product = p; });
    if (!product) return;
    var bag = product.bagKg;
    var open = el("tr", "sub");
    open.appendChild(el("td", "", result.from + " opening"));
    open.appendChild(qtyCell(product.openingKg, bag));
    for (var i = 0; i < 4; i++) open.appendChild(el("td"));
    open.appendChild(qtyCell(product.openingKg, bag));
    body.appendChild(open);
    result.days.forEach(function (d) {
      if (d.product !== code) return;
      var tr = el("tr", d.closingKg < 0 ? "bad" : "");
      tr.appendChild(el("td", "", d.date));
      tr.appendChild(qtyCell(d.openingKg, bag));
      tr.appendChild(d.receivedKg ? qtyCell(d.receivedKg, bag) : el("td", "num", ""));
      tr.appendChild(el("td", "src", d.sources.join("; ")));
      tr.appendChild(d.soldKg ? qtyCell(d.soldKg, bag) : el("td", "num", ""));
      tr.appendChild(el("td", "num", d.sales || ""));
      tr.appendChild(qtyCell(d.closingKg, bag));
      body.appendChild(tr);
    });
    var total = el("tr", "total");
    total.appendChild(el("td", "", "Period total"));
    total.appendChild(qtyCell(product.openingKg, bag));
    total.appendChild(qtyCell(product.receivedKg, bag));
    total.appendChild(el("td"));
    total.appendChild(qtyCell(product.soldKg, bag));
    total.appendChild(el("td"));
    total.appendChild(qtyCell(product.closingKg, bag));
    body.appendChild(total);
  }

  /* ---------- actions ---------- */

  function clearKind(kind) {
    api("POST", "api/clear?kind=" + encodeURIComponent(kind)).then(function () {
      flash(kind === "all" ? "All imported rows cleared. Settings kept." : "Cleared.", "ok");
      return refresh();
    }).catch(fail);
  }

  function runImport() {
    var kind = byId("imp-kind").value;
    var mode = byId("imp-mode").value;
    var file = byId("imp-file").files[0];
    var read = file ? file.text() : Promise.resolve(byId("imp-text").value);
    read.then(function (text) {
      if (!text || !text.trim()) throw new Error("Choose a file or paste the CSV first.");
      return api("POST", "api/import?kind=" + encodeURIComponent(kind) + "&mode=" + encodeURIComponent(mode), text, "text/csv");
    }).then(function (out) {
      var report = byId("import-report");
      clear(report);
      report.appendChild(el("p", "", out.rows + " rows imported (" + out.mode + "); " + out.total + " now loaded." +
        (out.warnings.length ? " " + out.warnings.length + " rows skipped:" : "")));
      if (out.warnings.length) {
        var ul = el("ul", "warn-list");
        out.warnings.forEach(function (w) { ul.appendChild(el("li", "", w)); });
        report.appendChild(ul);
      }
      flash("Imported. The reconciliation is up to date.", "ok");
      byId("imp-file").value = "";
      byId("imp-text").value = "";
      return refresh();
    }).catch(fail);
  }

  function saveSettings() {
    var body = {
      dealer: { name: byId("s-name").value.trim(), authorisation: byId("s-auth").value.trim(), place: byId("s-place").value.trim() },
      from: byId("s-from").value,
      to: byId("s-to").value,
      params: { maxBagsPerSale: parseInt(byId("s-cap").value || "0", 10), toleranceKg: parseInt(byId("s-tol").value || "0", 10) },
      productsCsv: byId("s-products").value,
      oformsCsv: byId("s-oforms").value
    };
    if (isNaN(body.params.maxBagsPerSale) || isNaN(body.params.toleranceKg)) {
      fail(new Error("The bags-per-sale limit and the tolerance must be whole numbers."));
      return;
    }
    // ISO dates compare as text; the server checks again.
    if (body.from && body.to && body.to < body.from) {
      fail(new Error("The period ends before it starts."));
      return;
    }
    api("PUT", "api/settings", body).then(function () {
      flash("Settings saved.", "ok");
      return refresh();
    }).catch(fail);
  }

  function showTab(name) {
    document.querySelectorAll("[data-tab]").forEach(function (b) {
      b.setAttribute("aria-pressed", b.getAttribute("data-tab") === name ? "true" : "false");
    });
    document.querySelectorAll(".panel").forEach(function (p) { p.hidden = p.id !== "panel-" + name; });
  }

  /* ---------- wiring ---------- */

  document.querySelectorAll("[data-tab]").forEach(function (b) {
    b.addEventListener("click", function () { flash(""); showTab(b.getAttribute("data-tab")); });
  });
  document.querySelectorAll("[data-sev]").forEach(function (b) {
    b.addEventListener("click", function () {
      sevFilter = b.getAttribute("data-sev");
      document.querySelectorAll("[data-sev]").forEach(function (o) { o.setAttribute("aria-pressed", o === b ? "true" : "false"); });
      drawExceptions();
    });
  });
  byId("load-example").addEventListener("click", function () {
    if (state && (state.rows.sales || state.rows.receipts) && !window.confirm("Replace everything loaded, and your settings, with the worked example?")) return;
    api("POST", "api/example").then(function () {
      flash("Worked example loaded: one invented month at an invented dealer.", "ok");
      return refresh();
    }).catch(fail);
  });
  byId("reg-product").addEventListener("change", drawRegister);
  byId("print-register").addEventListener("click", function () { window.print(); });
  byId("imp-run").addEventListener("click", runImport);
  byId("clear-all").addEventListener("click", function () {
    if (window.confirm("Clear every imported row? Products and settings are kept.")) clearKind("all");
  });
  byId("s-save").addEventListener("click", saveSettings);

  refresh().catch(fail);
})();
