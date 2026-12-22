// The pages' own script. Every page works without it, apart from live updates.
// Text is only ever set with textContent, never as HTML.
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
      var status = make("span", "badge");
      status.setAttribute("data-role", "status");
      item.appendChild(name);
      item.appendChild(status);
      list.appendChild(item);
    }
    return list.children[i];
  }

  var source = new EventSource(address);
  source.addEventListener("job", function (msg) {
    var e = JSON.parse(msg.data);
    var r = row(e.index, e.job);
    var status = r.querySelector("[data-role=status]");
    status.className = "badge " + e.class;
    status.textContent = e.status;
    r.querySelector("[data-role=reason]").textContent = e.reason;
    var all = Array.prototype.map.call(list.children, function (n) { return n.querySelector("[data-role=status]").textContent; });
    progress.textContent = all.filter(function (s) { return s !== "pending" && s !== "running"; }).length + " of " + all.length;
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
