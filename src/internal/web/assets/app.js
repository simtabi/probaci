// The pages' own script. Every page works without it, apart from live updates and
// the choice of a theme.
// Text is only ever set with textContent. The runners' pages take over one region of
// the same page as this server drew it anew, where every value is escaped.
(function () {
  "use strict";

  // A form with data-confirm asks first, in the dialog of the layout.
  var dialog = document.getElementById("confirm");
  var Modal = window.tabler && window.tabler.Modal;
  var waiting = null;
  document.addEventListener("submit", function (ev) {
    var form = ev.target;
    var text = form.getAttribute("data-confirm");
    if (!text || form === waiting) { return; }
    ev.preventDefault();
    if (!Modal) {
      if (window.confirm(text)) { waiting = form; form.requestSubmit(); }
      return;
    }
    document.getElementById("confirm-title").textContent = form.getAttribute("data-confirm-title");
    document.getElementById("confirm-text").textContent = text;
    var ok = document.getElementById("confirm-ok");
    ok.textContent = form.getAttribute("data-confirm-button");
    ok.onclick = function () { waiting = form; form.requestSubmit(); };
    Modal.getOrCreateInstance(dialog).show();
  });

  // Changing the theme keeps the rest of the address, such as the project.
  document.querySelectorAll('a[href^="?theme="]').forEach(function (a) {
    var u = new URL(window.location.href);
    u.searchParams.set("theme", a.getAttribute("href").slice(7));
    a.href = u.pathname + u.search;
  });

  document.querySelectorAll("details.accordion-item").forEach(function (d) {
    d.addEventListener("toggle", function () { d.firstElementChild.classList.toggle("collapsed", !d.open); });
  });

  // A tab keeps its place in the address, so that a reload and the live pages open it.
  var Tab = window.tabler && window.tabler.Tab;
  function tabs(root) {
    if (!Tab) { return; }
    root.querySelectorAll('[data-bs-toggle="tab"].active').forEach(function (a) { Tab.getOrCreateInstance(a); });
  }
  document.addEventListener("shown.bs.tab", function (ev) {
    var u = new URL(window.location.href);
    u.searchParams.set("tab", ev.target.getAttribute("data-bs-target").slice(1));
    window.history.replaceState(null, "", u);
  });

  // One line above the page says when it no longer shows what is going on.
  var notice = document.getElementById("notice");
  function say(text) {
    if (notice.textContent !== text) { notice.textContent = text; }
    notice.className = text ? "alert alert-warning mt-3 mb-0" : "";
  }
  var signedOut = "This page is no longer up to date. Open the link that probaci serve prints when it starts.";
  // The browser connects again by itself, unless the server refused it.
  function watch(source, lost) {
    var wait = 0;
    source.addEventListener("open", function () { window.clearTimeout(wait); wait = 0; say(""); });
    source.addEventListener("error", function () {
      if (source.readyState === EventSource.CLOSED) {
        window.clearTimeout(wait);
        say(signedOut);
        lost();
      } else if (!wait) {
        wait = window.setTimeout(function () { say("The connection to probaci serve is lost, so this page may be out of date."); lost(); }, 5000);
      }
    });
  }

  var region = document.getElementById("runners");
  var changes = region && region.getAttribute("data-events");
  if (changes && window.EventSource) {
    var pending = 0;
    var busy = function () {
      var at = document.activeElement;
      return region.contains(at) && !at.id || dialog.classList.contains("show");
    };
    var redraw = function () {
      window.clearTimeout(pending);
      window.fetch(window.location.href, { credentials: "same-origin" }).then(function (r) {
        if (r.status === 401) { say(signedOut); }
        if (!r.ok) { throw new Error(r.status); }
        return r.text();
      }).then(function (text) {
        var fresh = new DOMParser().parseFromString(text, "text/html").getElementById("runners");
        if (!fresh) { return; }
        var said = document.getElementById("runners-said");
        if (said.textContent !== fresh.getAttribute("data-summary")) { said.textContent = fresh.getAttribute("data-summary"); }
        // Not under someone's cursor, and not behind an open question. A tab is found again.
        if (busy()) {
          say("There is something new. It is shown when you leave this part of the page.");
          pending = window.setTimeout(later, 1000);
          return;
        }
        say("");
        var at = region.contains(document.activeElement) ? document.activeElement.id : "";
        fresh = document.adoptNode(fresh);
        region.replaceWith(fresh);
        region = fresh;
        tabs(region);
        var again = at && document.getElementById(at);
        if (again) { again.focus({ preventScroll: true }); }
      }).catch(function () { /* the next change tries again */ });
    };
    var later = function () {
      if (busy()) { pending = window.setTimeout(later, 1000); } else { redraw(); }
    };
    var follows = new EventSource(changes);
    follows.addEventListener("changed", redraw);
    follows.addEventListener("open", function () { if (notice.textContent) { redraw(); } }); // it missed what happened meanwhile
    watch(follows, function () {});
  }

  var log = document.getElementById("log");
  var follow = document.getElementById("follow");
  function toEnd() { if (log && follow && follow.checked) { log.scrollTop = log.scrollHeight; } }
  toEnd();

  var live = document.getElementById("live");
  var address = live && live.getAttribute("data-events");
  if (!address || !window.EventSource) { return; }

  // The stream repeats the run from the start, so the lines drawn by the server go.
  log.textContent = "";
  var list = document.getElementById("job-list");
  var progress = document.getElementById("progress");
  var bar = document.getElementById("bar");
  function make(tag, cls, text) {
    var n = document.createElement(tag);
    n.className = cls;
    n.textContent = text || "";
    return n;
  }
  function row(i, job) {
    while (list.children.length <= i) {
      var item = make("div", "list-group-item d-flex justify-content-between align-items-start");
      var name = make("span", "text-break", job);
      var reason = make("span", "d-block text-secondary small");
      reason.setAttribute("data-role", "reason");
      name.appendChild(reason);
      var status = make("span", "status");
      var word = make("span", "");
      word.setAttribute("data-role", "status");
      status.append(make("span", "status-dot"), word);
      var time = make("span", "text-secondary small me-2");
      time.setAttribute("data-role", "time");
      var end = make("span", "text-nowrap ms-2");
      end.append(time, status);
      item.append(name, end);
      list.appendChild(item);
    }
    return list.children[i];
  }

  // The same form as the server's: 120ms, 4.2s, 1m5s.
  function duration(ms) {
    if (ms < 1000) { return Math.round(ms) + "ms"; }
    if (ms < 59950) { return Math.round(ms / 100) / 10 + "s"; }
    var s = Math.round(ms / 1000);
    var h = Math.floor(s / 3600);
    return (h ? h + "h" : "") + Math.floor(s % 3600 / 60) + "m" + s % 60 + "s";
  }
  // The clock of each running job counts on here between the server's messages.
  window.setInterval(function () {
    Array.prototype.forEach.call(list.children, function (n) {
      if (n.since !== undefined) { n.querySelector("[data-role=time]").textContent = duration(performance.now() - n.since); }
    });
  }, 1000);

  var source = new EventSource(address);
  watch(source, function () { // the clocks stop, as nobody knows whether the jobs go on
    Array.prototype.forEach.call(list.children, function (n) { n.since = undefined; });
  });
  source.addEventListener("job", function (msg) {
    var e = JSON.parse(msg.data);
    var r = row(e.index, e.job);
    var status = r.querySelector("[data-role=status]");
    status.textContent = e.status;
    status.parentNode.className = "status " + e.class;
    status.previousElementSibling.classList.toggle("status-dot-animated", e.status === "running");
    r.querySelector("[data-role=reason]").textContent = e.reason;
    r.since = e.status === "running" ? performance.now() - e.ms : undefined;
    r.querySelector("[data-role=time]").textContent = e.status === "pending" ? "" : duration(e.ms);
    var all = Array.prototype.map.call(list.children, function (n) { return n.querySelector("[data-role=status]").textContent; });
    var over = all.filter(function (s) { return s !== "pending" && s !== "running"; }).length;
    progress.textContent = over + " of " + all.length;
    bar.max = all.length;
    bar.value = over;
  });
  source.addEventListener("line", function (msg) {
    var e = JSON.parse(msg.data);
    var li = document.createElement("li");
    var time = make("time", "", new Date(e.time).toLocaleTimeString([], { hour12: false }));
    time.setAttribute("datetime", e.time);
    li.append(time, " ", make("b", "", e.job), " " + e.text);
    log.appendChild(li);
    while (log.children.length > 5000) { log.removeChild(log.firstChild); }
    toEnd();
  });
  source.addEventListener("done", function () {
    source.close();
    window.location.reload(); // goes on to the finished run
  });
})();
