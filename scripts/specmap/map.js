"use strict";
(() => {
  const data = JSON.parse(document.getElementById("data").textContent);
  const $ = (id) => document.getElementById(id);
  const node = (tag, text, cls) => {
    const n = document.createElement(tag);
    if (text !== undefined) n.textContent = text;
    if (cls) n.className = cls;
    return n;
  };
  const link = (text, url) => {
    const a = node("a", text);
    a.target = "_blank";
    a.rel = "noopener noreferrer";
    a.href = url;
    return a;
  };
  const button = (text, action, cls = "link") => {
    const b = node("button", text, cls);
    b.onclick = action;
    return b;
  };
  const group = (cls, ...children) => {
    const d = node("div", undefined, cls);
    d.append(...children);
    return d;
  };
  const root =
    "https://github.com/patrick-1984/ai-minion/blob/" + data.revision + "/";
  const path = (p) => root + p.split("/").map(encodeURIComponent).join("/");
  const edges = data.edges,
    byId = new Map(),
    caps = new Map(),
    routes = new Map(),
    files = new Map();
  const incoming = new Map(),
    outgoing = new Map();
  function add(index, key, e) {
    if (!index.has(key)) index.set(key, []);
    if (!index.get(key).includes(e)) index.get(key).push(e);
  }
  const readable = (s) => s.replaceAll("-", " ").replaceAll("_", " ");
  const pretty = (s) =>
    readable(s)
      .replace(
        /\b(hub|api|cli|oidc|mcp|tls|apk|ssh|esp32|android|linux|macos|windows|worker|ios|web|thin|otp|qr)\b/gi,
        (w) =>
          ({
            hub: "Hub",
            worker: "Worker",
            android: "Android",
            linux: "Linux",
            windows: "Windows",
            macos: "macOS",
            web: "web",
            thin: "Thin",
            ios: "iOS",
          })[w.toLowerCase()] || w.toUpperCase(),
      )
      .replace(/^./, (c) => c.toUpperCase());
  const state = (s) => pretty(s.split(".").at(-1));
  const refs = (e) => [
    ...e.source.filter((s) => s.startsWith("code:")).map((s) => s.slice(5)),
    ...(e.paths || []),
  ];
  const keywords = new Map();
  for (const e of edges) {
    byId.set(e.id, e);
    add(caps, e.capability, e);
    add(incoming, e.to, e);
    add(outgoing, e.from, e);
    for (const k of e.source) if (!k.startsWith("code:")) add(routes, k, e);
    for (const k of [...refs(e), e.test.split("::")[0]]) add(files, k, e);
    keywords.set(
      e.id,
      [
        e.id,
        e.actor,
        e.event,
        e.outcome,
        e.from,
        e.to,
        e.scenario,
        e.requirement,
        e.text,
        e.test,
        ...e.source,
        ...(e.paths || []),
      ]
        .join(" ")
        .toLowerCase(),
    );
  }
  const start =
    byId.get("worker-linux-profiles.multi-profile-report") || edges[0];
  const layout = document.querySelector(".layout");
  const mobile = () => window.matchMedia("(max-width:620px)").matches;
  const asideSmall = () => window.matchMedia("(max-width:920px)").matches;
  let current = start,
    view = "flows",
    limit = 80,
    previous = [],
    resultKey = "";
  const params = () => ({
    q: $("query").value.toLowerCase().trim(),
    cap: $("cap").value,
    actor: $("actor").value,
    mode: $("mode").value,
  });
  for (const key of ["capabilities", "states", "transitions", "files"]) {
    const el = node("span");
    el.append(node("b", data.counts[key].toLocaleString("en-US")), " " + key);
    $("metrics").append(el);
  }
  function select(id, title, options) {
    $(id).add(new Option(title, ""));
    for (const item of options) $(id).add(new Option(pretty(item), item));
  }
  select("cap", "All capabilities", [...caps.keys()].sort());
  select("actor", "All actors", [...new Set(edges.map((e) => e.actor))].sort());
  function showBrowse(focus) {
    if (asideSmall()) layout.classList.add("browsing");
    if (focus) $("query").focus();
  }
  function filters(q = "", cap = "", actor = "", mode = "") {
    $("query").value = q;
    $("cap").value = cap;
    $("actor").value = actor;
    $("mode").value = mode;
    limit = 80;
    resultKey = "";
  }
  function index(mode) {
    view = mode;
    limit = 80;
    resultKey = "";
    document
      .querySelectorAll("nav button")
      .forEach((b) => b.setAttribute("aria-pressed", b.dataset.mode === mode));
    $("query").placeholder =
      mode === "files"
        ? "Find a source file"
        : mode === "routes"
          ? "Find an operation or route"
          : "Search the whole map";
    $("results").scrollTop = 0;
    list();
  }
  function list(reset = false) {
    const p = params(),
      words = p.q.split(/\s+/).filter(Boolean);
    if (reset) {
      limit = 80;
      resultKey = "";
      $("results").scrollTop = 0;
    }
    const ok = (e) =>
      (!p.cap || p.cap === e.capability) &&
      (!p.actor || p.actor === e.actor) &&
      (!p.mode || e.via.includes(p.mode));
    const match = (str) => words.every((w) => str.includes(w));
    let items;
    if (view === "flows") {
      items = edges.filter((e) => ok(e) && match(keywords.get(e.id)));
      if (p.q)
        items.sort((a, b) => Number(b.id === p.q) - Number(a.id === p.q));
    } else {
      const isFile = view === "files";
      items = Object.entries(isFile ? data.scope : data.registry).filter(
        ([k, info]) => {
          const owner = isFile ? info[1] : "";
          if (!match((k + " " + String(info)).toLowerCase())) return false;
          if (!p.cap && !p.actor && !p.mode) return true;
          const direct = (isFile ? files : routes).get(k) || [];
          return direct.some(ok) || (owner && caps.get(owner)?.some(ok));
        },
      );
    }
    const out = $("results");
    out.replaceChildren();
    $("matches").textContent =
      items.length.toLocaleString("en-US") +
      " " +
      (items.length === 1 ? "match" : "matches");
    if (!items.length)
      out.append(
        node(
          "p",
          "No matches. Try a shorter search or clear the filters.",
          "empty",
        ),
      );
    for (const item of items.slice(0, limit)) {
      if (view === "flows") {
        const e = item,
          b = button("", () => go(e), "result");
        b.append(
          node("small", pretty(e.capability)),
          node("b", e.scenario),
          node("span", pretty(e.actor) + " · " + readable(e.outcome)),
        );
        if (e === current) b.setAttribute("aria-current", "true");
        out.append(b);
      } else {
        const [k, v] = item,
          isFile = view === "files",
          refs = (isFile ? files : routes).get(k) || [];
        const b = button(
          "",
          () => showIndexItem(k, v, isFile, refs),
          "result index",
        );
        b.append(
          node(
            "small",
            isFile ? pretty(v[1]) + " · " + v[0] : pretty(k.split(":")[0]),
          ),
          node("b", k),
          node(
            "span",
            refs.length
              ? refs.length +
                  " direct reference" +
                  (refs.length === 1 ? "" : "s")
              : "Primary capability",
          ),
        );
        if (k === resultKey) b.setAttribute("aria-current", "true");
        out.append(b);
      }
    }
    if (items.length > limit)
      out.append(
        button(
          "Show more results",
          () => {
            const y = out.scrollTop;
            limit += 100;
            list();
            out.scrollTop = y;
          },
          "extra link",
        ),
      );
  }
  function showIndexItem(k, v, isFile, direct) {
    const p = params();
    const ok = (e) =>
      (!p.cap || p.cap === e.capability) &&
      (!p.actor || p.actor === e.actor) &&
      (!p.mode || e.via.includes(p.mode));
    let options = direct.filter(ok);
    const scoped = options.length === 0;
    if (scoped && isFile) options = (caps.get(v[1]) || []).filter(ok);
    if (!options.length) return;
    resultKey = k;
    go(options[0], false, true);
    const box = group(
      "sub",
      node("h3", isFile ? "Source index" : "Interface registration"),
      isFile ? link(k + " ↗", path(k)) : node("code", k),
      node("p", isFile ? v[0] + " · " + pretty(v[1]) : v, "note"),
      node(
        "p",
        scoped
          ? "Primary capability. This file has no direct citation in the current selection."
          : "Related scenarios",
        "note",
      ),
    );
    for (const e of options) box.append(button(e.scenario, () => go(e, true)));
    $("more").prepend(box);
    $("more").scrollIntoView({ block: "start" });
  }
  function go(e, reset = false, keep = false) {
    if (!e) return;
    if (e !== current) previous.push(current);
    if (!keep) {
      resultKey = "";
    }
    if (reset || (view !== "flows" && !keep)) {
      filters("", e.capability);
      index("flows");
    }
    current = e;
    layout.classList.remove("browsing");
    try {
      if (location.protocol !== "about:")
        history.replaceState(null, "", "#" + encodeURIComponent(e.id));
    } catch {}
    details();
    list();
    $("detail").scrollTop = 0;
    if (asideSmall()) $("detail").focus({ preventScroll: true });
    const selected = $("results").querySelector("[aria-current=true]");
    if (selected && !asideSmall() && !keep)
      selected.scrollIntoView({ block: "nearest" });
  }
  function branchPicker(steps, reverse) {
    const d = $("options");
    $("option-title").textContent = reverse
      ? "Incoming transitions"
      : "Outgoing transitions";
    $("option-state").textContent = reverse ? current.from : current.to;
    const q = $("option-query");
    q.value = "";
    const drawOptions = () => {
      const words = q.value.trim().toLowerCase().split(/\s+/);
      const filtered = steps.filter((e) =>
        words.every((w) => keywords.get(e.id).includes(w)),
      );
      const rows = $("steps");
      rows.replaceChildren();
      for (const e of filtered) {
        const b = button(
          "",
          () => {
            d.close();
            go(e, true);
          },
          "result",
        );
        b.append(
          node("small", pretty(e.capability) + " · " + pretty(e.actor)),
          node("b", e.scenario),
          node("span", readable(e.event) + " → " + readable(e.outcome)),
        );
        rows.append(b);
      }
      if (!filtered.length)
        rows.append(node("p", "No matching transitions.", "empty"));
      rows.scrollTop = 0;
    };
    q.oninput = drawOptions;
    q.onkeydown = (ev) => {
      if (ev.key === "Enter") $("steps").querySelector("button")?.click();
    };
    drawOptions();
    d.showModal();
    q.focus();
  }
  function neighborBox(id, steps, empty, reverse) {
    const panel = $(id);
    panel.replaceChildren();
    const max = mobile() ? 1 : 3;
    if (!steps.length) panel.append(node("div", empty, "rest"));
    for (const e of steps.slice(0, max)) {
      const b = button("", () => go(e, true), "node");
      b.append(
        node("small", pretty(e.actor) + " · " + readable(e.event)),
        node(
          "span",
          e.from === e.to
            ? "↻ " + pretty(e.outcome)
            : state(reverse ? e.from : e.to),
        ),
      );
      b.title = e.scenario;
      b.setAttribute("aria-label", e.scenario);
      panel.append(b);
    }
    if (steps.length > max)
      panel.append(
        button(
          "View all " + steps.length + (reverse ? " incoming" : " outgoing"),
          () => branchPicker(steps, reverse),
        ),
      );
  }
  function draw() {
    const e = current;
    function order(list = []) {
      return list
        .filter((x) => x !== e)
        .sort(
          (a, b) =>
            Number(b.capability === e.capability) -
              Number(a.capability === e.capability) ||
            Number(b.from !== b.to) - Number(a.from !== a.to),
        );
    }
    const left = order(incoming.get(e.from)),
      right = order(outgoing.get(e.to));
    neighborBox("from", left, "Entry state", true);
    neighborBox(
      "to",
      right,
      e.from === e.to ? "Continue in this state" : "Terminal state",
      false,
    );
    const card = group(
      "current",
      node("small", "From"),
      node("b", state(e.from)),
      node("div", "→ " + readable(e.event), "event"),
      node("small", "To"),
      node("b", state(e.to)),
    );
    card.title = e.from + " → " + e.to;
    $("focus").replaceChildren(card);
    const info = node(
      "span",
      left.length + " incoming · " + right.length + " outgoing",
    );
    $("paths").replaceChildren(info);

    requestAnimationFrame(lines);
  }
  function lines() {
    const svg = $("arcs");
    svg.replaceChildren();
    const box = svg.getBoundingClientRect();
    if (!box.width) return;
    const tight = mobile();
    function point(n, end) {
      const r = n.getBoundingClientRect();
      return tight
        ? [r.left - box.left + r.width / 2, (end ? r.bottom : r.top) - box.top]
        : [(end ? r.right : r.left) - box.left, r.top - box.top + r.height / 2];
    }
    function connect(a, b) {
      const [x, y] = point(a, true),
        [u, v] = point(b, false);
      const mx = (x + u) / 2,
        my = (y + v) / 2;
      const p = document.createElementNS("http://www.w3.org/2000/svg", "path");
      const d = tight
        ? "M" +
          x +
          " " +
          y +
          " C" +
          x +
          " " +
          my +
          " " +
          u +
          " " +
          my +
          " " +
          u +
          " " +
          v
        : "M" +
          x +
          " " +
          y +
          " C" +
          mx +
          " " +
          y +
          " " +
          mx +
          " " +
          v +
          " " +
          u +
          " " +
          v;
      p.setAttribute(
        "d",
        d +
          " M" +
          u +
          " " +
          v +
          (tight ? "l-4 -5m4 5l4 -5" : "l-5 -4m5 4l-5 4"),
      );
      p.setAttribute("fill", "none");
      p.setAttribute("stroke", "#68a598");
      p.setAttribute("stroke-width", "1.5");
      svg.append(p);
    }
    for (const n of $("from").querySelectorAll(".node")) connect(n, $("focus"));
    for (const n of $("to").querySelectorAll(".node")) connect($("focus"), n);
  }
  function details() {
    const e = current;
    $("title").textContent = e.scenario;
    $("domain").textContent = pretty(e.capability);
    $("identifier").textContent = e.id;
    const badge = node(
      "span",
      e.via.includes("manual") ? "Manual review" : "Test reference",
      "chip" + (e.via.includes("manual") ? " manual" : ""),
    );
    $("subtitle").replaceChildren(
      badge,
      node("span", "Actor · " + pretty(e.actor)),
      node("span", "Outcome · " + readable(e.outcome)),
    );
    if (previous.length)
      $("subtitle").append(
        button("← Back", () => {
          const prior = previous.pop();
          current = prior;
          go(prior, true);
        }),
      );
    draw();
    const story = $("story");
    story.replaceChildren();
    for (const key of ["WHEN", "THEN"]) {
      const parts = e.text
        .split("\n")
        .filter((l) => l.includes("**" + key + "**"));
      story.append(
        group(
          "",
          node("h3", key),
          node(
            "p",
            parts
              .map((l) =>
                l
                  .split("**" + key + "**")
                  .at(-1)
                  .trim(),
              )
              .join(" "),
          ),
        ),
      );
    }
    const proof = $("proof"),
      facts = group("facts");
    for (const [key, value] of Object.entries(e.expect)) {
      const pill = node("span", key + " ", "kv");
      pill.append(
        node("b", typeof value === "string" ? value : JSON.stringify(value)),
      );
      facts.append(pill);
    }
    proof.replaceChildren(
      group(
        "bar",
        node("h2", "Expected result"),
        group(
          "spec-links",
          link("Read scenario ↗", path(e.spec) + "?plain=1#L" + e.line),
          link("View source ↗", path(refs(e)[0])),
        ),
      ),
      facts,
      node("p", e.requirement, "note"),
    );
    const more = $("more");
    const test = link(e.test + " ↗", path(e.test.split("::")[0]));
    test.className = "test";
    more.replaceChildren(
      node("h2", "Evidence and scope"),
      test,
      node(
        "p",
        e.logs.length
          ? "Expected log signals · " + e.logs.join(" · ")
          : e.noLog,
        "note",
      ),
    );
    const groupBox = node("details");
    groupBox.append(
      node("summary", "States, conditions and linked inputs"),
      node("p", e.from + " → " + e.to),
    );
    for (const key of [
      "guard",
      "stay",
      "requires",
      "absent",
      "equal",
      "handoff",
      "sequence",
    ]) {
      if (e[key])
        groupBox.append(
          node(
            "p",
            pretty(key) +
              " · " +
              (typeof e[key] === "string" ? e[key] : JSON.stringify(e[key])),
          ),
        );
    }
    const links = group("tags");
    for (const ref of refs(e)) {
      const t = link(ref + " ↗", path(ref));
      t.className = "tag";
      links.append(t);
    }
    for (const key of e.source.filter((k) => !k.startsWith("code:"))) {
      const t = button(
        key,
        () => {
          filters(key);
          index("routes");
          showBrowse(false);
        },
        "tag",
      );
      t.title = data.registry[key];
      links.append(t);
    }
    groupBox.append(
      links,
      node("code", "python3 -B scripts/specmap/check.py --find " + e.id),
    );
    more.append(groupBox);
    const alts = edges.filter(
      (o) =>
        o !== e &&
        o.from === e.from &&
        o.event === e.event &&
        o.actor === e.actor,
    );
    if (alts.length) {
      const alternate = group(
        "sub",
        node("h3", "Other outcomes for this action"),
      );
      for (const a of alts)
        alternate.append(
          button(a.scenario + " → " + readable(a.outcome), () => go(a, true)),
        );
      more.append(alternate);
    }
    $("edition").textContent =
      data.revision === "main"
        ? "Working copy · source links use main"
        : "Source revision · " + data.revision.slice(0, 12);
    $("repo").href = path("openspec/README.md");
  }
  document.querySelectorAll("nav button").forEach(
    (b) =>
      (b.onclick = () => {
        filters();
        index(b.dataset.mode);
      }),
  );
  $("query").oninput = () => {
    if ($("query").value) $("cap").value = "";
    list(true);
  };
  for (const k of ["cap", "actor", "mode"])
    $(k).onchange = () => {
      if (k === "cap") $("query").value = "";
      list(true);
    };
  $("query").onkeydown = (e) => {
    if (e.key === "Enter") $("results").querySelector(".result")?.click();
  };
  $("clear").onclick = () => {
    filters();
    list(true);
  };
  $("domain").onclick = () => {
    filters("", current.capability);
    index("flows");
    showBrowse(false);
  };
  $("browse").onclick = () => showBrowse(true);
  $("return").onclick = () => {
    layout.classList.remove("browsing");
    $("detail").focus({ preventScroll: true });
  };
  $("options").querySelector(".close").onclick = () => $("options").close();
  $("info").onclick = () => $("guide").showModal();
  $("guide").querySelector("button").onclick = (e) => {
    e.preventDefault();
    $("guide").close();
  };
  document.addEventListener("keydown", (ev) => {
    if ($("guide").open || $("options").open) return;
    if (ev.key === "Escape" && layout.classList.contains("browsing"))
      layout.classList.remove("browsing");
    if (
      ev.key === "/" &&
      !ev.ctrlKey &&
      !ev.metaKey &&
      ev.target !== $("query")
    ) {
      ev.preventDefault();
      showBrowse(true);
      $("query").select();
    }
  });
  new ResizeObserver(lines).observe($("graph"));
  window.matchMedia("(max-width:620px)").addEventListener("change", draw);
  const requested = byId.get(location.hash.slice(1));
  current = requested || start;
  filters("", current.capability);
  index("flows");
  go(current);
})();
