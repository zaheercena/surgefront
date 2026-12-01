(function () {
  var root = document.getElementById("room");
  if (!root || root.getAttribute("data-live") !== "true") {
    return;
  }
  var target = root.getAttribute("data-target");
  var live = document.getElementById("status");
  var bar = document.getElementById("progress");
  var again = document.getElementById("again");
  var source = null;
  var timer = 0;

  function safeReturn(path) {
    return path === target && path.charAt(0) === "/" && path.indexOf("//") !== 0 && path.indexOf("\\") === -1;
  }

  function apply(data) {
    if (data.redirect && safeReturn(data.redirect)) {
      window.location.assign(data.redirect);
      return 0;
    }
    var text = data.message || "You are in line.";
    if (live) {
      live.textContent = text;
    }
    if (bar) {
      if (typeof data.progress === "number") {
        var pct = data.progress;
        if (pct < 0) {
          pct = 0;
        }
        if (pct > 100) {
          pct = 100;
        }
        bar.max = 100;
        bar.value = pct;
        bar.setAttribute("aria-valuenow", String(pct));
      } else {
        bar.removeAttribute("value");
        bar.removeAttribute("aria-valuenow");
      }
      bar.setAttribute("aria-valuetext", text);
    }
    if (again && (data.state === "expired" || data.error)) {
      again.hidden = false;
    }
    var wait = data.retry_after_ms || 5000;
    if (wait < 2000) {
      wait = 2000;
    }
    if (wait > 10000) {
      wait = 10000;
    }
    return wait;
  }

  function poll() {
    fetch(root.getAttribute("data-status"), {
      credentials: "same-origin",
      headers: { Accept: "application/json" }
    }).then(function (res) {
      return res.json().then(function (body) {
        return { status: res.status, body: body };
      });
    }).then(function (got) {
      var data = got.body || {};
      if (got.status === 401 || got.status === 404) {
        data.state = "expired";
        data.message = data.error && data.error.message;
        data.progress = 0;
      }
      var wait = apply(data);
      if (wait > 0 && data.state !== "expired") {
        timer = window.setTimeout(poll, wait);
      }
    }).catch(function () {
      if (live) {
        live.textContent = "Reconnecting.";
      }
      timer = window.setTimeout(poll, 5000);
    });
  }

  function startPoll() {
    if (source) {
      source.close();
      source = null;
    }
    poll();
  }

  if (window.EventSource) {
    source = new EventSource(root.getAttribute("data-events"));
    source.addEventListener("status", function (ev) {
      try {
        apply(JSON.parse(ev.data));
      } catch (err) {
        startPoll();
      }
    });
    source.onerror = function () {
      startPoll();
    };
  } else {
    startPoll();
  }

  document.addEventListener("visibilitychange", function () {
    if (document.visibilityState !== "visible" || source) {
      return;
    }
    if (timer) {
      window.clearTimeout(timer);
    }
    poll();
  });
})();
