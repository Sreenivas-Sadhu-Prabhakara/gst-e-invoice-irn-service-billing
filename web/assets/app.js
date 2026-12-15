/* GST e-invoice service billing — the local interface.
 *
 * It talks only to /api on the same loopback address this page was served from.
 * There is no other origin, no CDN and no outbound request of any kind.
 *
 * Every <option> this file creates is given an explicit value. An option with no
 * value submits its own label text, which is how a placeholder reading
 * "— not allocated —" ends up in somebody's register.
 */
(function () {
  "use strict";

  /* ---------- theme toggle (same behaviour as the shared kit) ---------- */
  var root = document.documentElement;
  function themeNow() {
    var t = root.getAttribute("data-theme");
    if (t) return t;
    return (window.matchMedia && window.matchMedia("(prefers-color-scheme: dark)").matches) ? "dark" : "light";
  }
  var themer = document.querySelector("[data-themer]");
  function paintThemer() {
    if (!themer) return;
    var dark = themeNow() === "dark";
    themer.textContent = dark ? "☀ Light" : "☾ Dark";
    themer.setAttribute("aria-label", dark ? "Switch to light theme" : "Switch to dark theme");
  }
  if (themer) {
    paintThemer();
    themer.addEventListener("click", function () {
      var next = themeNow() === "dark" ? "light" : "dark";
      root.setAttribute("data-theme", next);
      try { localStorage.setItem("omsme-theme", next); } catch (e) { /* private mode */ }
      paintThemer();
    });
  }

  /* ---------- small helpers ---------- */
  var $ = function (id) { return document.getElementById(id); };
  function el(tag, cls, text) {
    var n = document.createElement(tag);
    if (cls) n.className = cls;
    if (text !== undefined && text !== null) n.textContent = String(text);
    return n;
  }
  function clear(node) { while (node && node.firstChild) node.removeChild(node.firstChild); }

  // option builds an <option> with an EXPLICIT value, always.
  function option(value, label, selected) {
    var o = document.createElement("option");
    o.value = String(value);
    o.textContent = label;
    if (selected) o.selected = true;
    return o;
  }

  var flash = $("flash");
  function say(message, level) {
    if (!flash) return;
    flash.textContent = message;
    flash.hidden = !message;
    if (level) { flash.setAttribute("data-level", level); } else { flash.removeAttribute("data-level"); }
  }

  function api(method, path, body) {
    var init = { method: method, headers: { "Accept": "application/json" } };
    if (body !== undefined) {
      init.headers["Content-Type"] = "application/json";
      init.body = JSON.stringify(body);
    }
    return fetch(path, init).then(function (response) {
      return response.text().then(function (text) {
        var parsed = null;
        if (text) { try { parsed = JSON.parse(text); } catch (e) { parsed = null; } }
        if (!response.ok) {
          throw new Error((parsed && parsed.error) || ("the tool refused that (" + response.status + ")"));
        }
        return parsed;
      });
    });
  }

  // Rupees from a typed figure, as whole paise. Kept here so the interface
  // never sends a float: the figure goes over as an integer count of paise.
  function toPaise(raw) {
    var text = String(raw === undefined || raw === null ? "" : raw).trim()
      .replace(/[₹,\s]/g, "");
    if (text === "") return null;
    if (!/^-?\d*(\.\d{0,2})?$/.test(text)) return NaN;
    var negative = text.charAt(0) === "-";
    if (negative) text = text.slice(1);
    var bits = text.split(".");
    var whole = bits[0] === "" ? 0 : parseInt(bits[0], 10);
    var frac = bits.length > 1 ? (bits[1] + "00").slice(0, 2) : "00";
    var value = whole * 100 + parseInt(frac, 10);
    return negative ? -value : value;
  }

  function toMilli(raw) {
    var text = String(raw === undefined || raw === null ? "" : raw).trim();
    if (text === "") return null;
    if (!/^\d*(\.\d{0,3})?$/.test(text)) return NaN;
    var bits = text.split(".");
    var whole = bits[0] === "" ? 0 : parseInt(bits[0], 10);
    var frac = bits.length > 1 ? (bits[1] + "000").slice(0, 3) : "000";
    return whole * 1000 + parseInt(frac, 10);
  }

  function toRateBP(raw) {
    var text = String(raw === undefined || raw === null ? "" : raw).trim().replace(/%/g, "");
    if (text === "") return null;
    if (!/^\d*(\.\d{0,2})?$/.test(text)) return NaN;
    var bits = text.split(".");
    var whole = bits[0] === "" ? 0 : parseInt(bits[0], 10);
    var frac = bits.length > 1 ? (bits[1] + "00").slice(0, 2) : "00";
    return whole * 100 + parseInt(frac, 10);
  }

  function rupees(paise) {
    var value = Number(paise || 0);
    var negative = value < 0;
    if (negative) value = -value;
    var whole = Math.floor(value / 100);
    var frac = value % 100;
    return (negative ? "-" : "") + whole + "." + (frac < 10 ? "0" + frac : frac);
  }

  function percent(bp) {
    var value = Number(bp || 0) / 100;
    return String(Math.round(value * 100) / 100);
  }

  /* ---------- state ---------- */
  var state = null;          // the last /api/state response
  var current = null;        // the invoice open in the editor, as returned by the API
  var lines = [];            // the line rows in the editor

  /* ---------- tabs ---------- */
  var tabs = Array.prototype.slice.call(document.querySelectorAll("[data-tab]"));
  function showTab(name) {
    tabs.forEach(function (button) {
      var on = button.getAttribute("data-tab") === name;
      button.setAttribute("aria-pressed", on ? "true" : "false");
      var panel = $("panel-" + button.getAttribute("data-tab"));
      if (panel) panel.hidden = !on;
    });
  }
  tabs.forEach(function (button) {
    button.addEventListener("click", function () { showTab(button.getAttribute("data-tab")); });
  });

  /* ---------- rendering ---------- */

  function fillStates(select, selected) {
    clear(select);
    select.appendChild(option("", "— choose a state —", !selected));
    (state.states || []).forEach(function (s) {
      select.appendChild(option(s.code, s.code + " · " + s.name, s.code === selected));
    });
  }

  function renderNotices() {
    $("notice-irn").textContent = state.notices.irn;
    $("notice-payload").textContent = state.notices.payload;
    $("notice-gstr1").textContent = state.notices.gstr1;
    $("notice-sac").textContent = state.notices.sac;
    $("rounding-note").textContent = state.notices.rounding;
    $("data-file").textContent = state.dataFile.split("/").pop();
    $("data-file").title = state.dataFile;
    $("data-file-2").textContent = state.dataFile;
  }

  function renderSetup() {
    var box = $("setup");
    var list = $("setup-list");
    clear(list);
    var items = (state.unconfirmed || []).slice();
    if (!state.supplier || !state.supplier.gstin) items.unshift("your own business details and GSTIN (not entered)");
    if (!state.services || state.services.length === 0) items.push("the service catalogue is empty");
    items.forEach(function (text) { list.appendChild(el("li", null, text)); });
    box.hidden = items.length === 0;
  }

  function renderCounts() {
    var box = $("counts");
    clear(box);
    var s = state.summary || {};
    [
      ["Draft", s.draft, "amber"],
      ["Payload prepared", s.prepared, ""],
      ["Marked uploaded", s.uploaded, ""],
      ["IRN recorded", s.irnRecorded, "green"],
      ["Will not cost", s.willNotCost, s.willNotCost ? "red" : ""]
    ].forEach(function (row) {
      var c = el("div", "c " + (row[2] || ""));
      c.appendChild(el("div", "n", row[1] || 0));
      c.appendChild(el("div", "l", row[0]));
      box.appendChild(c);
    });
  }

  function stageChip(status) {
    var cls = "chip";
    if (status === "irn-recorded") cls += " green";
    else if (status === "uploaded-by-operator") cls += " tool";
    else if (status === "prepared") cls += " amber";
    return cls;
  }

  function renderInvoices() {
    var body = $("invoice-table").tBodies[0];
    clear(body);
    var rows = state.invoices || [];
    $("invoices-empty").hidden = rows.length > 0;
    rows.forEach(function (row) {
      var tr = document.createElement("tr");
      tr.appendChild(el("td", "mono", row.number));
      tr.appendChild(el("td", null, row.date || ""));
      var client = el("td");
      client.appendChild(el("div", null, row.client));
      if (row.clientGstin) client.appendChild(el("div", "mono", row.clientGstin));
      tr.appendChild(client);
      tr.appendChild(el("td", "mono", row.placeOfSupply));
      tr.appendChild(el("td", null, row.levy));
      tr.appendChild(el("td", "num", rupees(row.total)));
      var irn = el("td", "mono nowrap", row.irn ? row.irn.slice(0, 12) + "…" : "—");
      if (row.irn) irn.title = row.irn;
      tr.appendChild(irn);
      var stage = el("td");
      var chip = el("span", stageChip(row.status), row.statusLabel);
      stage.appendChild(chip);
      if (row.draft) stage.appendChild(el("div", "hint", row.blockers + " thing(s) to settle"));
      if (row.supersededBy) stage.appendChild(el("div", "hint", "superseded by " + row.supersededBy));
      tr.appendChild(stage);
      var actions = el("td");
      var open = el("button", "btn ghost small", "Open");
      open.type = "button";
      open.addEventListener("click", function () { say(""); openInvoice(row.number); });
      actions.appendChild(open);
      tr.appendChild(actions);
      body.appendChild(tr);
    });

    var broken = $("willnotcost");
    clear(broken);
    var keys = Object.keys(state.willNotCost || {});
    if (keys.length) {
      var ul = el("ul", "findings");
      keys.sort().forEach(function (number) {
        var li = el("li");
        li.setAttribute("data-level", "fix");
        li.appendChild(el("span", "lvl", "will not cost"));
        li.appendChild(el("span", null, number + " — " + state.willNotCost[number]));
        ul.appendChild(li);
      });
      broken.appendChild(ul);
    }
  }

  function renderServices() {
    var body = $("service-table").tBodies[0];
    clear(body);
    var rows = state.services || [];
    $("services-empty").hidden = rows.length > 0;
    rows.forEach(function (s) {
      var tr = document.createElement("tr");
      tr.appendChild(el("td", null, s.key));
      tr.appendChild(el("td", "mono", s.sac));
      tr.appendChild(el("td", "num", percent(s.rate)));
      tr.appendChild(el("td", null, s.source || "—"));
      tr.appendChild(el("td", null, s.effectiveFrom || "—"));
      var conf = el("td");
      conf.appendChild(el("span", s.confirmed ? "chip green" : "chip amber",
        s.confirmed ? "confirmed by you" : "not confirmed"));
      tr.appendChild(conf);
      var actions = el("td");
      var edit = el("button", "btn ghost small", "Edit");
      edit.type = "button";
      edit.addEventListener("click", function () { loadService(s); });
      var drop = el("button", "btn ghost small", "Remove");
      drop.type = "button";
      drop.addEventListener("click", function () {
        api("DELETE", "/api/service?key=" + encodeURIComponent(s.key))
          .then(function () { say("Removed " + s.key + ".", "ok"); return refresh(); })
          .catch(function (err) { say(err.message, "bad"); });
      });
      actions.appendChild(edit);
      actions.appendChild(drop);
      tr.appendChild(actions);
      body.appendChild(tr);
    });

    var box = $("headings");
    clear(box);
    var grid = el("div", "headings");
    (state.headings || []).forEach(function (h) {
      var card = el("div", "h");
      card.appendChild(el("div", "code", "SAC heading " + h.code));
      card.appendChild(el("div", "lab", h.label));
      card.appendChild(el("p", "n", h.note));
      grid.appendChild(card);
    });
    box.appendChild(grid);
  }

  function renderStateTable() {
    var body = $("state-table").tBodies[0];
    clear(body);
    (state.states || []).forEach(function (s) {
      var tr = document.createElement("tr");
      tr.appendChild(el("td", "mono", s.code));
      tr.appendChild(el("td", null, s.name));
      tr.appendChild(el("td", null, s.levySGST ? "SGST" : "UTGST"));
      var checked = el("td");
      checked.appendChild(el("span", s.verified ? "chip green" : "chip amber",
        s.verified ? "checked by you" : "not checked"));
      tr.appendChild(checked);
      tr.appendChild(el("td", "hint", s.note || ""));
      body.appendChild(tr);
    });
  }

  function renderSettings() {
    var sp = state.supplier || {};
    $("sp-name").value = sp.name || "";
    $("sp-gstin").value = sp.gstin || "";
    fillStates($("sp-state"), sp.stateCode || "");
    $("sp-addr1").value = sp.address1 || "";
    $("sp-city").value = sp.city || "";
    $("sp-pin").value = sp.pincode || "";
    $("sp-phone").value = sp.phone || "";
    $("sp-email").value = sp.email || "";

    var p = state.params || {};
    var th = p.eInvoiceTurnover || {};
    $("th-value").value = th.set ? rupees(th.value) : "";
    $("th-source").value = th.source || "";
    $("th-from").value = th.effectiveFrom || "";
    $("th-confirmed").value = th.confirmed ? "yes" : "no";
    $("to-value").value = p.turnoverSet ? rupees(p.turnoverPaise) : "";
    $("to-basis").value = p.turnoverBasis || "";
    var rw = p.reportingWindowDays || {};
    $("rw-value").value = rw.set ? String(rw.value) : "";
    $("rw-source").value = rw.source || "";
    $("rw-from").value = rw.effectiveFrom || "";
    $("rw-confirmed").value = rw.confirmed ? "yes" : "no";
  }

  function renderEditorPickers() {
    var basis = $("inv-basis");
    var chosen = basis.value;
    clear(basis);
    basis.appendChild(option("", "— choose how it was decided —", !chosen));
    (state.bases || []).forEach(function (b) {
      basis.appendChild(option(b.value, b.label, b.value === chosen));
    });
    showBasisRule();
    fillStates($("inv-pos"), $("inv-pos").value);
    fillStates($("cl-state"), $("cl-state").value);
  }

  function showBasisRule() {
    var chosen = $("inv-basis").value;
    var found = (state.bases || []).filter(function (b) { return b.value === chosen; })[0];
    $("basis-rule").textContent = found ? found.rule : "";
  }

  /* ---------- the line editor ---------- */

  function renderLines() {
    var body = $("line-table").tBodies[0];
    clear(body);
    lines.forEach(function (line, index) {
      var tr = document.createElement("tr");

      var serviceCell = el("td");
      var select = document.createElement("select");
      select.appendChild(option("", "— choose a service —", !line.service));
      (state.services || []).forEach(function (s) {
        select.appendChild(option(s.key, s.key + " · SAC " + s.sac + " · " + percent(s.rate) + "%",
          s.key === line.service));
      });
      select.addEventListener("change", function () { lines[index].service = select.value; });
      serviceCell.appendChild(select);
      tr.appendChild(serviceCell);

      tr.appendChild(textCell(index, "description", line.description, "what the job was"));
      tr.appendChild(textCell(index, "unit", line.unit, "NOS / HUR / MTR"));
      tr.appendChild(textCell(index, "qty", line.qty, "1.000", true));
      tr.appendChild(textCell(index, "unitRate", line.unitRate, "0.00", true));
      tr.appendChild(textCell(index, "discount", line.discount, "0.00", true));

      var actions = el("td");
      var drop = el("button", "btn ghost small", "Remove");
      drop.type = "button";
      drop.addEventListener("click", function () { lines.splice(index, 1); renderLines(); });
      actions.appendChild(drop);
      tr.appendChild(actions);
      body.appendChild(tr);
    });
    if (lines.length === 0) {
      var tr = document.createElement("tr");
      var td = el("td", "empty", "No lines yet.");
      td.colSpan = 7;
      tr.appendChild(td);
      body.appendChild(tr);
    }
  }

  function textCell(index, field, value, placeholder, numeric) {
    var td = el("td", numeric ? "num" : null);
    var input = document.createElement("input");
    input.type = "text";
    input.value = value === undefined || value === null ? "" : String(value);
    input.placeholder = placeholder || "";
    if (numeric) input.className = "num";
    input.addEventListener("input", function () { lines[index][field] = input.value; });
    td.appendChild(input);
    return td;
  }

  /* ---------- the costed view ---------- */

  function renderCosted(payload) {
    var box = $("costed");
    if (!payload || !payload.costed) { box.hidden = true; return; }
    box.hidden = false;
    var c = payload.costed;
    current = payload;

    // The tax verdict, with the two codes it compared.
    var v = c.verdict;
    var vbox = $("verdict");
    clear(vbox);
    var panel = el("div", "verdict");
    panel.appendChild(el("div", "levy", v.levy));
    panel.appendChild(el("p", "why", v.reason));
    panel.appendChild(el("p", "rule",
      "supplier " + v.supplierState + " · place of supply " + v.placeOfSupply + " · " + v.rule));
    vbox.appendChild(panel);

    // Lines.
    $("statehalf-head").textContent = (v.stateHalf || "SGST") + " ₹";
    var body = $("costed-table").tBodies[0];
    clear(body);
    (c.lines || []).forEach(function (line) {
      var tr = document.createElement("tr");
      var service = el("td");
      service.appendChild(el("div", null, line.service));
      service.appendChild(el("div", "hint", line.description || ""));
      tr.appendChild(service);
      var sac = el("td", "mono", line.sac);
      if (line.sacLevel === "heading") sac.title = "a four-digit heading, not a six-digit code";
      tr.appendChild(sac);
      tr.appendChild(el("td", "num", (Number(line.qty) / 1000).toFixed(3)));
      tr.appendChild(el("td", "num", rupees(line.unitRate)));
      tr.appendChild(el("td", "num", rupees(line.taxable)));
      tr.appendChild(el("td", "num", percent(line.rate)));
      tr.appendChild(el("td", "num", rupees(line.tax.cgst)));
      tr.appendChild(el("td", "num", rupees(line.tax.sgst)));
      tr.appendChild(el("td", "num", rupees(line.tax.igst)));
      tr.appendChild(el("td", "num", rupees(line.total)));
      body.appendChild(tr);
    });
    var foot = $("costed-table").tFoot;
    clear(foot);
    var ftr = document.createElement("tr");
    var label = el("td", null, "Invoice");
    label.colSpan = 4;
    ftr.appendChild(label);
    ftr.appendChild(el("td", "num", rupees(c.taxable)));
    ftr.appendChild(el("td", "num", ""));
    ftr.appendChild(el("td", "num", rupees(c.tax.cgst)));
    ftr.appendChild(el("td", "num", rupees(c.tax.sgst)));
    ftr.appendChild(el("td", "num", rupees(c.tax.igst)));
    ftr.appendChild(el("td", "num", rupees(c.total)));
    foot.appendChild(ftr);
    $("amount-words").textContent = c.amountInWords;

    // The e-invoice verdict.
    var ebox = $("einvoice");
    clear(ebox);
    var e = c.eInvoice;
    var cls = "verdict " + (e.decision === "required" ? "required"
      : e.decision === "not-required" ? "notrequired" : "cannot");
    var ev = el("div", cls);
    ev.appendChild(el("div", "levy", e.headline));
    ev.appendChild(el("p", "rule", e.thresholdCompared));
    var checks = el("ul", "checks");
    (e.checks || []).forEach(function (check) {
      var li = el("li");
      li.appendChild(el("span", "outcome " + check.outcome, "[" + check.outcome + "]"));
      li.appendChild(el("span", null, check.name + " — " + check.detail));
      li.appendChild(el("span", "rule", check.rule + (check.verified ? " · figure confirmed by you" : "")));
      checks.appendChild(li);
    });
    ev.appendChild(checks);
    ebox.appendChild(ev);

    // Findings.
    renderFindings($("findings"), c.findings);

    // Payload and stage.
    var pstate = $("payload-state");
    clear(pstate);
    var stage = el("div", "stageline");
    stage.appendChild(el("span", stageChip(c.invoice.status), c.invoice.status === "draft"
      ? "Draft — cannot be prepared yet" : c.invoice.statusLabel || c.invoice.status));
    pstate.appendChild(stage);
    if (c.invoice.status === "prepared" && c.invoice.preparedAt) {
      pstate.appendChild(el("p", "hint", "Payload written at " + c.invoice.preparedAt + " on this machine. Nothing was sent."));
    }
    if (c.invoice.uploadedOn) {
      pstate.appendChild(el("p", "hint",
        "You said you uploaded it on " + c.invoice.uploadedOn + " via " + (c.invoice.uploadChannel || "—") +
        ". This tool recorded being told at " + (c.invoice.uploadMarkedAt || "—") + ". It cannot verify the upload."));
    }
    if (payload.payloadError) {
      pstate.appendChild(el("p", "hint", "No payload: " + payload.payloadError));
    }
    $("payload-text").textContent = payload.payload || "";
    $("payload-details").hidden = !payload.payload;
    $("prepare").disabled = !payload.payload || c.invoice.status === "irn-recorded";
    var link = $("download-payload");
    if (payload.payload) {
      link.href = "/api/payload.json?number=" + encodeURIComponent(c.invoice.number);
      link.removeAttribute("aria-disabled");
    } else {
      link.href = "#";
      link.setAttribute("aria-disabled", "true");
    }

    // The portal record.
    var prbox = $("portal-record");
    clear(prbox);
    if (c.invoice.portal) {
      var p = c.invoice.portal;
      var card = el("div", "verdict notrequired");
      card.appendChild(el("div", "levy", "IRN recorded from the portal"));
      card.appendChild(el("p", "rule", "IRN " + p.irn));
      card.appendChild(el("p", "why", "Acknowledgement " + p.ackNo + " of " + (p.ackDate || "—") +
        ", via " + (p.channel || "—") + ". Recorded here at " + p.recordedAt + "."));
      prbox.appendChild(card);
      var checksList = el("ul", "findings");
      (p.checks || []).forEach(function (f) { checksList.appendChild(findingNode(f)); });
      prbox.appendChild(checksList);
    }
    ["pr-irn", "pr-ack", "pr-ackdate", "pr-channel", "pr-qr"].forEach(function (id) {
      $(id).disabled = c.invoice.status !== "uploaded-by-operator";
    });
    $("record-reply").disabled = c.invoice.status !== "uploaded-by-operator";
    $("mark-uploaded").disabled = c.invoice.status !== "prepared";
  }

  function findingNode(f) {
    var li = el("li");
    li.setAttribute("data-level", f.level);
    li.appendChild(el("span", "lvl", f.level === "fix" ? "must be settled" : f.level));
    li.appendChild(el("span", null, f.text));
    if (f.basis) li.appendChild(el("span", "src", f.basis));
    return li;
  }

  function renderFindings(box, findings) {
    clear(box);
    if (!findings || findings.length === 0) {
      box.appendChild(el("p", "empty", "Nothing flagged on this invoice. That is not a finding that it is correct — only that none of this tool's checks caught anything."));
      return;
    }
    var ul = el("ul", "findings");
    var order = { fix: 0, warn: 1, note: 2 };
    findings.slice().sort(function (a, b) { return (order[a.level] || 3) - (order[b.level] || 3); })
      .forEach(function (f) { ul.appendChild(findingNode(f)); });
    box.appendChild(ul);
  }

  /* ---------- loading and saving ---------- */

  function refresh() {
    return api("GET", "/api/state").then(function (data) {
      state = data;
      renderNotices();
      renderSetup();
      renderCounts();
      renderInvoices();
      renderServices();
      renderStateTable();
      renderSettings();
      renderEditorPickers();
      renderLines();
    });
  }

  function openInvoice(number) {
    return api("GET", "/api/invoice?number=" + encodeURIComponent(number)).then(function (data) {
      var inv = data.costed.invoice;
      $("inv-number").value = inv.number;
      $("inv-date").value = inv.date || "";
      $("cl-name").value = inv.recipient.name || "";
      $("cl-gstin").value = inv.recipient.gstin || "";
      renderEditorPickers();
      $("cl-state").value = inv.recipient.stateCode || "";
      $("cl-addr1").value = inv.recipient.address1 || "";
      $("cl-city").value = inv.recipient.city || "";
      $("cl-pin").value = inv.recipient.pincode || "";
      $("inv-basis").value = inv.basis || "";
      showBasisRule();
      $("inv-pos").value = inv.placeOfSupply || "";
      $("inv-site").value = inv.siteAddress || "";
      $("inv-notes").value = inv.notes || "";
      lines = (inv.lines || []).map(function (line) {
        return {
          service: line.service,
          description: line.description,
          unit: line.unit,
          qty: (Number(line.qty) / 1000).toFixed(3),
          unitRate: rupees(line.unitRate),
          discount: line.discount ? rupees(line.discount) : ""
        };
      });
      renderLines();
      renderCosted(data);
      showTab("invoice");
    }).catch(function (err) { say(err.message, "bad"); });
  }

  function collectInvoice() {
    var out = {
      number: $("inv-number").value,
      date: $("inv-date").value,
      recipient: {
        name: $("cl-name").value,
        gstin: $("cl-gstin").value,
        stateCode: $("cl-state").value,
        address1: $("cl-addr1").value,
        city: $("cl-city").value,
        pincode: $("cl-pin").value
      },
      basis: $("inv-basis").value,
      placeOfSupply: $("inv-pos").value,
      siteAddress: $("inv-site").value,
      notes: $("inv-notes").value,
      lines: []
    };
    for (var i = 0; i < lines.length; i++) {
      var line = lines[i];
      var qty = toMilli(line.qty);
      var unitRate = toPaise(line.unitRate);
      var discount = line.discount ? toPaise(line.discount) : 0;
      if (qty === null || isNaN(qty)) throw new Error("line " + (i + 1) + ": the quantity is not a number with up to three decimals");
      if (unitRate === null || isNaN(unitRate)) throw new Error("line " + (i + 1) + ": the rate is not an amount");
      if (discount === null || isNaN(discount)) throw new Error("line " + (i + 1) + ": the discount is not an amount");
      if (!line.service) throw new Error("line " + (i + 1) + ": choose the service from your catalogue");
      out.lines.push({
        service: line.service,
        description: line.description || "",
        unit: line.unit || "",
        qty: qty,
        unitRate: unitRate,
        discount: discount
      });
    }
    if (out.lines.length === 0) throw new Error("an invoice with no lines is not an invoice");
    return out;
  }

  $("invoice-form").addEventListener("submit", function (event) {
    event.preventDefault();
    var body;
    try { body = collectInvoice(); } catch (err) { say(err.message, "bad"); return; }
    api("PUT", "/api/invoice", body)
      .then(function (data) {
        renderCosted(data);
        return refresh().then(function () { say("Saved " + body.number + ".", "ok"); });
      })
      .catch(function (err) { say(err.message, "bad"); });
  });

  $("add-line").addEventListener("click", function () {
    lines.push({ service: "", description: "", unit: "NOS", qty: "1", unitRate: "", discount: "" });
    renderLines();
  });

  $("new-invoice").addEventListener("click", function () {
    $("invoice-form").reset();
    renderEditorPickers();
    lines = [];
    renderLines();
    $("costed").hidden = true;
    current = null;
    say("");
  });

  $("inv-basis").addEventListener("change", showBasisRule);

  $("suggest").addEventListener("click", function () {
    var prefix = $("inv-prefix").value;
    var date = $("inv-date").value || state.today;
    api("GET", "/api/next-number?prefix=" + encodeURIComponent(prefix) + "&date=" + encodeURIComponent(date))
      .then(function (data) {
        if (!data.suggestion) { say("Give a prefix from a series you already use.", "bad"); return; }
        $("inv-number").value = data.suggestion;
        say(data.note);
      })
      .catch(function (err) { say(err.message, "bad"); });
  });

  $("prepare").addEventListener("click", function () {
    if (!current) return;
    var number = current.costed.invoice.number;
    api("POST", "/api/prepare?number=" + encodeURIComponent(number))
      .then(function () {
        say("Payload written. Nothing has been sent — download it and upload it yourself.", "ok");
        return openInvoice(number).then(refresh);
      })
      .catch(function (err) { say(err.message, "bad"); });
  });

  $("mark-uploaded").addEventListener("click", function () {
    if (!current) return;
    var number = current.costed.invoice.number;
    api("POST", "/api/uploaded", {
      number: number,
      uploadedOn: $("up-date").value,
      channel: $("up-channel").value
    })
      .then(function (data) {
        renderCosted(data);
        return refresh().then(function () {
          say("Recorded that you uploaded it. This tool cannot verify that.", "ok");
        });
      })
      .catch(function (err) { say(err.message, "bad"); });
  });

  $("record-reply").addEventListener("click", function () {
    if (!current) return;
    var number = current.costed.invoice.number;
    api("POST", "/api/portal-reply", {
      number: number,
      reply: {
        irn: $("pr-irn").value,
        ackNo: $("pr-ack").value,
        ackDate: $("pr-ackdate").value,
        signedQr: $("pr-qr").value,
        channel: $("pr-channel").value
      }
    })
      .then(function (data) {
        renderCosted(data);
        return refresh().then(function () {
          say("The portal's reply is on the record. The invoice is locked.", "ok");
        });
      })
      .catch(function (err) { say(err.message, "bad"); });
  });

  /* ---------- catalogue ---------- */

  function loadService(s) {
    $("sv-key").value = s.key;
    $("sv-sac").value = s.sac;
    $("sv-rate").value = percent(s.rate);
    $("sv-source").value = s.source || "";
    $("sv-from").value = s.effectiveFrom || "";
    $("sv-confirmed").value = s.confirmed ? "yes" : "no";
    $("sv-note").value = s.note || "";
  }

  $("service-form").addEventListener("submit", function (event) {
    event.preventDefault();
    var rate = toRateBP($("sv-rate").value);
    if (rate === null || isNaN(rate)) { say("The GST rate is not a percentage.", "bad"); return; }
    api("PUT", "/api/service", {
      key: $("sv-key").value,
      sac: $("sv-sac").value,
      rate: rate,
      source: $("sv-source").value,
      effectiveFrom: $("sv-from").value,
      confirmed: $("sv-confirmed").value === "yes",
      note: $("sv-note").value
    })
      .then(function (saved) {
        say("Saved " + saved.key + ".", "ok");
        $("service-form").reset();
        return refresh();
      })
      .catch(function (err) { say(err.message, "bad"); });
  });

  /* ---------- settings ---------- */

  $("supplier-form").addEventListener("submit", function (event) {
    event.preventDefault();
    api("PUT", "/api/settings", {
      supplier: {
        name: $("sp-name").value,
        gstin: $("sp-gstin").value,
        stateCode: $("sp-state").value,
        address1: $("sp-addr1").value,
        city: $("sp-city").value,
        pincode: $("sp-pin").value,
        phone: $("sp-phone").value,
        email: $("sp-email").value
      }
    })
      .then(function (data) { state = data; say("Saved.", "ok"); return refresh(); })
      .catch(function (err) { say(err.message, "bad"); });
  });

  $("params-form").addEventListener("submit", function (event) {
    event.preventDefault();
    var threshold = toPaise($("th-value").value);
    var turnover = toPaise($("to-value").value);
    var windowRaw = $("rw-value").value.trim();
    if (isNaN(threshold)) { say("The threshold is not an amount.", "bad"); return; }
    if (isNaN(turnover)) { say("Your turnover is not an amount.", "bad"); return; }
    if (windowRaw !== "" && !/^\d+$/.test(windowRaw)) { say("The reporting window is a whole number of days.", "bad"); return; }
    api("PUT", "/api/settings", {
      params: {
        eInvoiceTurnover: {
          value: threshold === null ? 0 : threshold,
          set: threshold !== null,
          source: $("th-source").value,
          effectiveFrom: $("th-from").value,
          confirmed: $("th-confirmed").value === "yes"
        },
        reportingWindowDays: {
          value: windowRaw === "" ? 0 : parseInt(windowRaw, 10),
          set: windowRaw !== "",
          source: $("rw-source").value,
          effectiveFrom: $("rw-from").value,
          confirmed: $("rw-confirmed").value === "yes"
        },
        turnoverPaise: turnover === null ? 0 : turnover,
        turnoverSet: turnover !== null,
        turnoverBasis: $("to-basis").value
      }
    })
      .then(function (data) { state = data; say("Saved.", "ok"); return refresh(); })
      .catch(function (err) { say(err.message, "bad"); });
  });

  $("state-form").addEventListener("submit", function (event) {
    event.preventDefault();
    api("PUT", "/api/state-row", {
      code: $("st-code").value,
      name: $("st-name").value,
      levySGST: $("st-levy").value === "sgst",
      verified: $("st-verified").value === "yes",
      note: $("st-note").value
    })
      .then(function () { say("Saved the row.", "ok"); $("state-form").reset(); return refresh(); })
      .catch(function (err) { say(err.message, "bad"); });
  });

  /* ---------- GSTR-1 ---------- */

  $("build-gstr1").addEventListener("click", function () {
    var period = $("g1-period").value;
    if (!period) { say("Choose a month.", "bad"); return; }
    api("GET", "/api/gstr1?period=" + encodeURIComponent(period))
      .then(function (data) {
        var box = $("gstr1-out");
        clear(box);
        var head = el("div", "verdict");
        head.appendChild(el("div", "levy", data.invoices + " invoice(s) to " + data.recipients + " registered client(s)"));
        head.appendChild(el("p", "why", "Taxable ₹" + rupees(data.taxable) +
          " · CGST ₹" + rupees(data.tax.cgst) + " · " + (data.tax.stateHalf || "SGST") + " ₹" + rupees(data.tax.sgst) +
          " · IGST ₹" + rupees(data.tax.igst) + " · total ₹" + rupees(data.total)));
        head.appendChild(el("p", "rule", "layout " + data.layoutVersion));
        box.appendChild(head);
        var findings = el("div");
        renderFindings(findings, data.findings);
        box.appendChild(findings);
        var pre = el("pre", null, JSON.stringify(data.document, null, 2));
        box.appendChild(pre);
        var link = $("download-gstr1");
        link.href = "/api/gstr1.json?period=" + encodeURIComponent(period);
        link.removeAttribute("aria-disabled");
        say("");
      })
      .catch(function (err) { say(err.message, "bad"); });
  });

  $("download-gstr1").setAttribute("aria-disabled", "true");
  $("download-payload").setAttribute("aria-disabled", "true");

  /* ---------- go ---------- */
  refresh().catch(function (err) { say(err.message, "bad"); });
})();
