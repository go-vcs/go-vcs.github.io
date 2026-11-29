"use strict";
// The page is a thin renderer: every result is the JSON that goVcsRun returns
// from the Go wasm. Nothing here parses YAML, expressions or pkt-lines.
(function () {
  var $ = function (id) { return document.getElementById(id); };
  var body = document.body;
  var ready = false;

  function el(tag, cls, text) {
    var e = document.createElement(tag);
    if (cls) e.className = cls;
    if (text != null) e.textContent = text;
    return e;
  }
  function clear(n) { while (n.firstChild) n.removeChild(n.firstChild); return n; }
  function status(cls, text) {
    var s = $("status"); s.className = cls; $("status-text").textContent = text;
  }

  // ---- loading ----
  function loadScript(src) {
    return new Promise(function (ok, bad) {
      var s = document.createElement("script");
      s.src = src; s.onload = ok; s.onerror = function () { bad(new Error("could not load " + src)); };
      document.head.appendChild(s);
    });
  }
  function boot() {
    return loadScript(body.dataset.exec).then(function () {
      var go = new Go();
      var url = body.dataset.wasm;
      var p = (WebAssembly.instantiateStreaming
        ? WebAssembly.instantiateStreaming(fetch(url), go.importObject)
        : Promise.reject(new Error("no streaming")))
        .catch(function () {
          return fetch(url).then(function (r) {
            if (!r.ok) throw new Error("HTTP " + r.status + " for " + url);
            return r.arrayBuffer();
          }).then(function (b) { return WebAssembly.instantiate(b, go.importObject); });
        });
      return p.then(function (res) {
        go.run(res.instance);
        return new Promise(function (ok, bad) {
          var n = 0;
          var t = setInterval(function () {
            if (globalThis.goVcsReady) { clearInterval(t); ok(); }
            else if (++n > 200) { clearInterval(t); bad(new Error("the engine did not start")); }
          }, 25);
        });
      });
    });
  }

  function run(name, input, opts) {
    try {
      return JSON.parse(globalThis.goVcsRun(name, input, opts || ""));
    } catch (e) {
      return { ok: false, error: "engine error: " + e };
    }
  }

  // ---- shared rendering ----
  function errBox(msg) { return el("div", "err", msg); }
  function chips(list) {
    var d = el("div", "chips");
    (list || []).forEach(function (x) { d.appendChild(el("span", null, x)); });
    return d;
  }
  function table(head, rows) {
    var wrap = el("div", "scroll"), t = el("table"), th = el("tr");
    head.forEach(function (h) { th.appendChild(el("th", null, h)); });
    t.appendChild(th);
    rows.forEach(function (r) {
      var tr = el("tr");
      r.forEach(function (c) { tr.appendChild(el("td", "m", c)); });
      t.appendChild(tr);
    });
    wrap.appendChild(t); return wrap;
  }
  function pre(text) { return el("pre", null, text); }
  function section(out, title) { out.appendChild(el("h2", null, title)); }
  function sub(out, title) { var h = el("h2", null, title); h.style.marginTop = "16px"; out.appendChild(h); }

  // ---- workflow ----
  function renderWorkflow(out, r) {
    clear(out);
    var o = r.output || {};
    if (o.parse_error) {
      out.appendChild(errBox("Refused at line " + o.parse_error.line + ", column " + o.parse_error.col + ":\n" + o.parse_error.msg));
      return;
    }
    if (!r.ok) out.appendChild(errBox(r.error));
    if (o.name !== undefined) {
      section(out, "Workflow");
      out.appendChild(el("div", null, o.name || "(unnamed)"));
      sub(out, "Triggers");
      var rows = (o.triggers || []).map(function (t) {
        var f = [];
        if (t.types) f.push("types: " + t.types.join(", "));
        if (t.branches) f.push("branches: " + t.branches.join(", "));
        if (t.tags) f.push("tags: " + t.tags.join(", "));
        if (t.paths) f.push("paths: " + t.paths.join(", "));
        if (t.crons) f.push("cron: " + t.crons.join(", "));
        return [t.event, f.join("; ") || "-"];
      });
      out.appendChild(table(["event", "filters"], rows));
    }
    if (o.match) {
      sub(out, "Would this event start it?");
      var m = el("div");
      m.appendChild(el("span", o.match.matches ? "ok" : "no", o.match.matches ? "Yes" : "No"));
      m.appendChild(document.createTextNode(" for " + o.match.event + (o.match.error ? " (" + o.match.error + ")" : "")));
      out.appendChild(m);
    }
    if (o.levels) {
      sub(out, "Job graph (" + o.plan.jobs.length + " job instance" + (o.plan.jobs.length === 1 ? "" : "s") + ")");
      var byKey = {};
      o.plan.jobs.forEach(function (j) { byKey[j.key] = j; });
      var g = el("div", "graph");
      o.levels.forEach(function (lvl, i) {
        if (i > 0) g.appendChild(el("div", "arrow", "\u2192"));
        var c = el("div", "lvl");
        c.appendChild(el("h3", null, "stage " + i));
        lvl.forEach(function (k) {
          var n = el("div", "node", k), j = byKey[k];
          if (j && j.needs && j.needs.length) n.appendChild(el("small", null, "needs " + j.needs.join(", ")));
          c.appendChild(n);
        });
        g.appendChild(c);
      });
      out.appendChild(g);
      sub(out, "Expanded jobs");
      out.appendChild(table(["key", "name", "runs-on", "matrix", "level"], o.plan.jobs.map(function (j) {
        var mx = (j.matrix_keys || []).map(function (k) { return k + "=" + JSON.stringify(j.matrix[k]); }).join(" ");
        return [j.key, j.name, (j.runs_on || []).join(", "), mx || "-", String(j.level)];
      })));
      sub(out, "Plan.String()");
      out.appendChild(pre(o.plan_text));
    }
  }
  function wfOpts() {
    var o = { event: $("wf-event").value.trim(), ref: $("wf-ref").value.trim(), base_ref: $("wf-base").value.trim(), action: $("wf-action").value.trim() };
    var files = $("wf-files").value.split("\n").map(function (s) { return s.trim(); }).filter(Boolean);
    if (files.length) o.files = files;
    var c = $("wf-ctx").value.trim();
    if (c) {
      try { o.contexts = JSON.parse(c); } catch (e) { return { bad: "Contexts are not JSON: " + e.message }; }
    }
    return o;
  }
  function doWorkflow() {
    var o = wfOpts(), out = $("wf-out");
    $("wf-size").textContent = $("wf-in").value.length + " characters";
    if (o.bad) { clear(out).appendChild(errBox(o.bad)); return; }
    renderWorkflow(out, run("workflow", $("wf-in").value, JSON.stringify(o)));
  }

  // ---- expression ----
  function doExpression() {
    var out = clear($("ex-out"));
    var r = run("expression", $("ex-in").value, $("ex-ctx").value);
    if (!r.ok) { out.appendChild(errBox(r.error)); return; }
    section(out, "Value");
    out.appendChild(pre(JSON.stringify(r.output.value, null, 2)));
    out.appendChild(el("div", "meta", "type: " + r.output.type + " \u00b7 as text: " + JSON.stringify(r.output.text)));
  }

  // ---- pkt-line ----
  function renderPkt(out, r) {
    clear(out);
    if (!r.ok) { out.appendChild(errBox(r.error)); return; }
    var o = r.output;
    section(out, "Packets (" + o.packets.length + ")");
    if (o.packet_error) out.appendChild(errBox("framing refused: " + o.packet_error));
    if (o.packets.length) {
      out.appendChild(table(["#", "kind", "bytes", "payload"], o.packets.map(function (p, i) {
        return [String(i + 1), p.kind, String(p.len), p.text || ""];
      })));
    }
    sub(out, "Command requests (" + o.requests.length + ")");
    if (!o.requests.length) out.appendChild(el("div", "meta", "No complete request in this input."));
    o.requests.forEach(function (q) {
      var b = el("div", "req");
      b.appendChild(el("h3", null, q.command + (q.agent ? "  (agent " + q.agent + ")" : "")));
      if (q.error) b.appendChild(errBox(q.error));
      if (q.args && q.args.length) b.appendChild(pre(q.args.join("\n")));
      if (q.parsed) b.appendChild(pre(JSON.stringify(q.parsed, null, 2)));
      out.appendChild(b);
    });
  }
  function doPkt() { renderPkt($("pk-out"), run("pktline", $("pk-wire").value)); }
  function doEncode() {
    var r = run("pktline-encode", $("pk-lines").value);
    if (!r.ok) { clear($("pk-out")).appendChild(errBox(r.error)); return; }
    $("pk-wire").value = r.output.wire;
    doPkt();
  }

  // ---- ref names ----
  function doRefs() {
    var out = clear($("rn-out")), r = run("refnames", $("rn-in").value);
    if (!r.ok) { out.appendChild(errBox(r.error)); return; }
    var refs = r.output.refs;
    section(out, refs.length + " name" + (refs.length === 1 ? "" : "s"));
    if (r.output.truncated) out.appendChild(errBox("Only the first names were checked."));
    out.appendChild(table(["ref", "verdict", "on APFS / NTFS it is"], refs.map(function (x) {
      var v = x.valid ? "accepted" : "refused: " + x.error;
      var f = "";
      if (x.valid) {
        f = x.fold_key;
        if (x.collides_with) f += "\nSAME FILE AS " + x.collides_with.join(", ");
        if (x.file_and_directory_with) f += "\nFILE AND DIRECTORY WITH " + x.file_and_directory_with.join(", ");
      }
      return [x.ref, v, f];
    })));
  }

  // ---- push request ----
  function doPush() {
    var out = clear($("rp-out")), r = run("receivepack", $("rp-in").value), o = r.output;
    if (!r.ok) out.appendChild(errBox(r.error));
    if (!o) return;
    section(out, "Commands (" + o.commands.length + ")");
    if (o.commands.length) out.appendChild(table(["action", "old", "new", "ref"], o.commands.map(function (c) { return [c.action, c.old, c.new, c.ref]; })));
    if (r.ok) {
      var on = [];
      Object.keys(o.capabilities || {}).forEach(function (k) {
        var v = o.capabilities[k]; if (v === true) on.push(k); else if (v) on.push(k + "=" + v);
      });
      sub(out, "Capabilities");
      out.appendChild(chips(on.length ? on : ["none"]));
      if (o.push_options && o.push_options.length) { sub(out, "Push options"); out.appendChild(pre(o.push_options.join("\n"))); }
      var m = el("div");
      m.appendChild(document.createTextNode("Pack expected: " + (o.wants_pack ? "yes" : "no (delete only)") + " · folding collision: "));
      m.appendChild(el("span", o.fold_collision ? "no" : "ok", o.fold_collision ? o.fold_a + " vs " + o.fold_b : "none"));
      out.appendChild(m);
    }
    sub(out, "Framed bytes"); out.appendChild(pre(o.wire));
  }

  // ---- examples ----
  var WF = {
    "Matrix and a dependent job": "name: ci\non:\n  push:\n    branches: [main]\n    paths: ['**.go', go.mod]\n  pull_request:\njobs:\n  test:\n    runs-on: ${{ matrix.os }}\n    strategy:\n      fail-fast: false\n      matrix:\n        os: [ubuntu-latest, macos-latest]\n        go: ['1.26', '1.27']\n        exclude:\n          - os: macos-latest\n            go: '1.26'\n    steps:\n      - uses: actions/checkout@v7\n      - run: go test ./...\n  release:\n    needs: test\n    if: startsWith(github.ref, 'refs/tags/')\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo release\n",
    "Fan-out and fan-in": "name: pipeline\non: [push]\njobs:\n  lint:\n    runs-on: ubuntu-latest\n    steps: [{run: make lint}]\n  unit:\n    runs-on: ubuntu-latest\n    steps: [{run: make unit}]\n  integration:\n    needs: [lint, unit]\n    runs-on: ubuntu-latest\n    steps: [{run: make integration}]\n  deploy:\n    needs: integration\n    runs-on: ubuntu-latest\n    steps: [{run: make deploy}]\n",
    "Invalid: job needs a job that does not exist": "on: push\njobs:\n  build:\n    needs: nowhere\n    runs-on: ubuntu-latest\n    steps:\n      - run: make\n",
    "Invalid: step with both uses and run": "on: push\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: actions/checkout@v7\n        run: make\n",
    "Invalid: a dependency cycle": "on: push\njobs:\n  a:\n    needs: b\n    runs-on: ubuntu-latest\n    steps: [{run: x}]\n  b:\n    needs: a\n    runs-on: ubuntu-latest\n    steps: [{run: y}]\n",
    "Invalid: YAML alias bomb": "on: push\nx: &a [1,1,1,1,1,1,1,1,1,1]\ny: &b [*a,*a,*a,*a,*a,*a,*a,*a,*a,*a]\nz: &c [*b,*b,*b,*b,*b,*b,*b,*b,*b,*b]\nw: &d [*c,*c,*c,*c,*c,*c,*c,*c,*c,*c]\nv: &e [*d,*d,*d,*d,*d,*d,*d,*d,*d,*d]\nu: &f [*e,*e,*e,*e,*e,*e,*e,*e,*e,*e]\njobs: {}\n"
  };
  var EX = {
    "Branch and event test": ["contains(github.ref, 'release') || github.event_name == 'push'", '{\n  "github": {"ref": "refs/heads/release-1", "event_name": "push"}\n}'],
    "format and join": ["format('{0}/{1}@{2}', github.repository, join(matrix.go, ','), github.sha)", '{\n  "github": {"repository": "go-vcs/forge", "sha": "296e52b"},\n  "matrix": {"go": ["1.26", "1.27"]}\n}'],
    "fromJSON and toJSON": ["toJSON(fromJSON('{\"a\":[1,2,{\"b\":null}]}'))", "{}"],
    "Object filter": ["join(github.event.commits.*.message, ' | ')", '{\n  "github": {"event": {"commits": [{"message": "fix parser"}, {"message": "add test"}]}}\n}'],
    "Status functions": ["success() && !cancelled()", "{}"],
    "Invalid: unterminated string": ["format('{0}, 1)", "{}"],
    "Invalid: unknown function": ["frobnicate(1)", "{}"]
  };
  var PK = {
    "ls-refs for branches": "command=ls-refs\nagent=git/2.50.0\nobject-format=sha1\n0001\nsymrefs\npeel\nref-prefix refs/heads/\nref-prefix HEAD\n0000",
    "fetch one commit": "command=fetch\nagent=git/2.50.0\n0001\nthin-pack\nno-progress\nofs-delta\nwant 0187d0f65c437d795709b9f00a800ced09b3d87e\nhave 9f35f3ca7a68bba132c9367be0cb8e042f0e7747\ndone\n0000",
    "Two requests in a row": "command=ls-refs\n0001\nsymrefs\n0000\ncommand=fetch\n0001\nwant 296e52baa8805b34c39956554ee739d7f7838b8d\ndone\n0000",
    "Refused: not a hex object id": "command=fetch\n0001\nwant not-an-object-id\n0000",
    "Refused: shallow is not advertised": "command=fetch\n0001\nshallow 0187d0f65c437d795709b9f00a800ced09b3d87e\ndeepen 1\n0000",
    "Refused: unsupported capability": "command=ls-refs\nobject-format=sha256\n0001\n0000",
    "Refused: reserved length 0003": "0003"
  };
  var RN = {
    "Fine on Linux, one file on a Mac": "refs/heads/main\nrefs/heads/Main\nrefs/heads/feature/login\nrefs/heads/feature/LOGIN",
    "A file and a directory": "refs/heads/release\nrefs/heads/Release/1.0",
    "Unicode: composed and decomposed": "refs/heads/café\nrefs/heads/café\nrefs/tags/v1.0",
    "Refused: git-check-ref-format": "refs/heads/a..b\nrefs/heads/has space\nrefs/heads/x.lock\nrefs/heads/trailing/\nrefs/heads/at@{brace\nrefs/stash\nHEAD",
    "Refused: Windows device names and .LOCK": "refs/heads/CON\nrefs/heads/aux.txt\nrefs/heads/main.LOCK\nrefs/heads/ok"
  };
  var Z = "0000000000000000000000000000000000000000";
  var A = "0187d0f65c437d795709b9f00a800ced09b3d87e", B = "9f35f3ca7a68bba132c9367be0cb8e042f0e7747";
  var RP = {
    "Push a new branch": Z + " " + A + " refs/heads/feature\\0report-status-v2 side-band-64k atomic object-format=sha1 agent=git/2.50.0\n0000",
    "Update and delete": B + " " + A + " refs/heads/main\\0report-status delete-refs ofs-delta\n" + A + " " + Z + " refs/heads/old\n0000",
    "Push options": Z + " " + A + " refs/heads/x\\0report-status push-options\n0000\nci.skip\nreviewer=ana\n0000",
    "Case collision (macOS, Windows)": Z + " " + A + " refs/heads/Fix\\0report-status\n" + Z + " " + A + " refs/heads/fix\n0000",
    "Refused: file and directory": Z + " " + A + " refs/heads/a\\0report-status\n" + Z + " " + A + " refs/heads/a/b\n0000",
    "Refused: shallow line": "shallow " + A + "\n" + Z + " " + A + " refs/heads/x\\0report-status\n0000",
    "Refused: bad ref name": Z + " " + A + " refs/heads/a..b\\0report-status\n0000"
  };
  function fill(sel, map, onPick) {
    Object.keys(map).forEach(function (k) { var o = el("option", null, k); o.value = k; sel.appendChild(o); });
    sel.addEventListener("change", function () { onPick(sel.value); });
    onPick(sel.value);
  }

  // ---- wiring ----
  function debounce(f, ms) { var t; return function () { clearTimeout(t); t = setTimeout(f, ms); }; }
  function live(ids, f) {
    var d = debounce(function () { if (ready) f(); }, 250);
    ids.forEach(function (id) { $(id).addEventListener("input", d); });
  }
  var TABS = ["workflow", "expression", "pktline", "refnames", "push"];
  function tab(name) {
    TABS.forEach(function (n) {
      var on = n === name;
      $("t-" + n).setAttribute("aria-selected", on ? "true" : "false");
      $("p-" + n).classList.toggle("on", on);
    });
    try { history.replaceState(null, "", "#" + name); } catch (e) { /* no history */ }
  }
  Array.prototype.forEach.call(document.querySelectorAll(".tabs button"), function (b) {
    b.addEventListener("click", function () { tab(b.dataset.tab); });
  });

  fill($("wf-example"), WF, function (k) { $("wf-in").value = WF[k]; if (ready) doWorkflow(); });
  fill($("ex-example"), EX, function (k) { $("ex-in").value = EX[k][0]; $("ex-ctx").value = EX[k][1]; if (ready) doExpression(); });
  fill($("pk-example"), PK, function (k) { $("pk-lines").value = PK[k]; if (ready) doEncode(); });

  fill($("rn-example"), RN, function (k) { $("rn-in").value = RN[k]; if (ready) doRefs(); });
  fill($("rp-example"), RP, function (k) { $("rp-in").value = RP[k]; if (ready) doPush(); });
  $("rn-run").addEventListener("click", doRefs);
  $("rp-run").addEventListener("click", doPush);
  live(["rn-in"], doRefs);
  live(["rp-in"], doPush);
  $("wf-run").addEventListener("click", doWorkflow);
  $("ex-run").addEventListener("click", doExpression);
  $("pk-run").addEventListener("click", doPkt);
  $("pk-encode").addEventListener("click", doEncode);
  live(["wf-in", "wf-event", "wf-ref", "wf-base", "wf-action", "wf-files", "wf-ctx"], doWorkflow);
  live(["ex-in", "ex-ctx"], doExpression);
  live(["pk-wire"], doPkt);

  var h = location.hash.replace("#", "");
  if (TABS.indexOf(h) > 0) tab(h);

  boot().then(function () {
    ready = true;
    status("ready", "Engine ready. Running locally in your browser; no network is used.");
    doWorkflow(); doExpression(); doEncode(); doRefs(); doPush();
  }).catch(function (e) {
    status("failed", "The engine failed to load: " + e.message + ". Try a hard refresh.");
  });
})();
