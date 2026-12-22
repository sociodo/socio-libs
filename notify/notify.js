// The bell and the device switch of socio-libs/notify. No dependencies: it
// looks for [data-notify] and [data-notify-push-page] when the page loads.
(function () {
  'use strict';

  function csrf() {
    return (document.body && document.body.getAttribute('data-csrf')) || '';
  }

  function post(url, body) {
    return fetch(url, {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': csrf() },
      body: body ? JSON.stringify(body) : '{}'
    });
  }

  // The VAPID public key (base64 URL) as bytes.
  function keyBytes(b64) {
    var pad = '='.repeat((4 - (b64.length % 4)) % 4);
    var raw = atob((b64 + pad).replace(/-/g, '+').replace(/_/g, '/'));
    var out = new Uint8Array(raw.length);
    for (var i = 0; i < raw.length; i++) out[i] = raw.charCodeAt(i);
    return out;
  }

  var isIOS = /iPad|iPhone|iPod/.test(navigator.userAgent) ||
    (navigator.platform === 'MacIntel' && navigator.maxTouchPoints > 1);
  var standalone = window.navigator.standalone === true ||
    (window.matchMedia && window.matchMedia('(display-mode: standalone)').matches);
  var canPush = 'serviceWorker' in navigator && 'PushManager' in window && 'Notification' in window;

  var registration = null;
  function sw() {
    if (!registration) registration = navigator.serviceWorker.register('/sw.js', { scope: '/' });
    return registration;
  }

  function currentSub() {
    return sw().then(function (reg) { return reg.pushManager.getSubscription(); });
  }

  // The device switch, in the panel or on a page.
  function pushBox(box, cfg) {
    if (!box || !cfg.key) return;
    var T = cfg.text;
    box.hidden = false;
    function render(state) {
      box.innerHTML = '';
      var p = document.createElement('p');
      p.className = 'notify-push-text';
      var btn = null;
      if (state === 'ios') p.textContent = T.ios;
      else if (state === 'unsupported') p.textContent = T.unsupported;
      else if (state === 'denied') p.textContent = T.denied;
      else {
        p.textContent = state === 'on' ? T.on : state === 'failed' ? T.failed : T.off;
        btn = document.createElement('button');
        btn.type = 'button';
        btn.className = state === 'on' ? 'notify-push-btn off' : 'notify-push-btn';
        btn.textContent = state === 'on' ? T.disable : T.enable;
        btn.addEventListener('click', function () {
          btn.disabled = true;
          (state === 'on' ? disable() : enable()).then(render, function () { render('failed'); });
        });
      }
      box.appendChild(p);
      if (btn) box.appendChild(btn);
    }
    function enable() {
      return Notification.requestPermission().then(function (perm) {
        if (perm !== 'granted') return perm === 'denied' ? 'denied' : 'off';
        return sw().then(function (reg) {
          return reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: keyBytes(cfg.key) });
        }).then(function (sub) {
          return post(cfg.subscribe, sub.toJSON()).then(function (res) {
            if (!res.ok) throw new Error('subscribe ' + res.status);
            return 'on';
          });
        });
      });
    }
    function disable() {
      return currentSub().then(function (sub) {
        if (!sub) return 'off';
        return post(cfg.unsubscribe, { endpoint: sub.endpoint }).then(function () {
          return sub.unsubscribe();
        }).then(function () { return 'off'; });
      });
    }
    if (!canPush) return render(isIOS && !standalone ? 'ios' : 'unsupported');
    if (Notification.permission === 'denied') return render('denied');
    currentSub().then(function (sub) { render(sub ? 'on' : 'off'); }, function () { render('unsupported'); });
  }

  // The words, from the application (Phrases).
  function texts(el) {
    try { return JSON.parse(el.getAttribute('data-text')) || {}; } catch (e) { return {}; }
  }

  function configOf(el) {
    return {
      panel: el.getAttribute('data-panel'),
      seen: el.getAttribute('data-seen'),
      count: el.getAttribute('data-count'),
      subscribe: el.getAttribute('data-subscribe'),
      unsubscribe: el.getAttribute('data-unsubscribe'),
      key: el.getAttribute('data-key'),
      text: texts(el)
    };
  }

  function setBadge(root, n) {
    var badge = root.querySelector('[data-notify-badge]');
    var bell = root.querySelector('.notify-bell');
    if (badge) {
      badge.hidden = n === 0;
      badge.textContent = n > 99 ? '99+' : String(n);
    }
    var T = root.__cfg.text;
    if (bell) bell.setAttribute('aria-label', T.label + ': ' + (n === 0 ? T.nothing : String(T.unseen).replace('%d', n)));
    // The number on the installed app's icon, where it is possible.
    try {
      if (n > 0 && navigator.setAppBadge) navigator.setAppBadge(n);
      else if (navigator.clearAppBadge) navigator.clearAppBadge();
    } catch (e) { /* it does not matter */ }
  }

  function bell(root) {
    var cfg = configOf(root);
    root.__cfg = cfg;
    var btn = root.querySelector('.notify-bell');
    var panel = root.querySelector('.notify-panel');
    var body = root.querySelector('[data-notify-body]');
    var open = false;

    function close() {
      open = false;
      panel.hidden = true;
      btn.setAttribute('aria-expanded', 'false');
    }
    function show() {
      open = true;
      // On narrow screens the panel is fixed: it goes right under the bell.
      panel.style.setProperty('--notify-top', Math.round(btn.getBoundingClientRect().bottom + 8) + 'px');
      panel.hidden = false;
      btn.setAttribute('aria-expanded', 'true');
      fetch(cfg.panel, { credentials: 'same-origin', headers: { Accept: 'text/html' } })
        .then(function (res) {
          if (!res.ok) throw new Error(res.status);
          return res.text();
        })
        .then(function (html) {
          body.innerHTML = html;
          if (cfg.seen) post(cfg.seen).then(function (res) { if (res.ok) setBadge(root, 0); });
        })
        .catch(function () {
          body.innerHTML = '';
          var p = document.createElement('p');
          p.className = 'notify-empty';
          p.textContent = cfg.text.loadFailed;
          body.appendChild(p);
        });
      pushBox(root.querySelector('[data-notify-push]'), cfg);
    }
    btn.addEventListener('click', function (e) {
      e.stopPropagation();
      if (open) close(); else show();
    });
    document.addEventListener('click', function (e) {
      if (open && !root.contains(e.target)) close();
    });
    document.addEventListener('keydown', function (e) {
      if (open && e.key === 'Escape') { close(); btn.focus(); }
    });

    function refresh() {
      if (!cfg.count || document.visibilityState !== 'visible') return;
      fetch(cfg.count, { credentials: 'same-origin', headers: { Accept: 'application/json' } })
        .then(function (res) { return res.ok ? res.json() : null; })
        .then(function (d) { if (d && typeof d.unseen === 'number' && !open) setBadge(root, d.unseen); })
        .catch(function () {});
    }
    setInterval(refresh, 120000);
    document.addEventListener('visibilitychange', refresh);
    if (canPush) {
      navigator.serviceWorker.addEventListener('message', function (e) {
        if (e.data && e.data.type === 'notify:refresh') refresh();
      });
    }
    var badge = root.querySelector('[data-notify-badge]');
    setBadge(root, badge && !badge.hidden ? parseInt(badge.textContent, 10) || 0 : 0);

    // The device belongs to whoever signed in: if someone else signed in on
    // this phone, the subscription becomes theirs (once per browser session).
    if (canPush && cfg.key && Notification.permission === 'granted') {
      var mark = 'notify-sub:' + cfg.subscribe;
      try {
        if (!sessionStorage.getItem(mark)) {
          currentSub().then(function (sub) {
            if (sub) post(cfg.subscribe, sub.toJSON());
            try { sessionStorage.setItem(mark, '1'); } catch (e) {}
          });
        }
      } catch (e) { /* no sessionStorage: nothing happens */ }
    }
  }

  // On signing out, the device stops getting that account's messages.
  function logout(form, cfg) {
    form.addEventListener('submit', function (e) {
      if (form.__notifyDone || !canPush || !cfg.key) return;
      e.preventDefault();
      form.__notifyDone = true;
      var go = function () { form.submit(); };
      var t = setTimeout(go, 1500);
      currentSub().then(function (sub) {
        if (!sub) return;
        return post(cfg.unsubscribe, { endpoint: sub.endpoint }).then(function () { return sub.unsubscribe(); });
      }).then(function () { clearTimeout(t); go(); }, function () { clearTimeout(t); go(); });
    });
  }

  function init() {
    var roots = document.querySelectorAll('[data-notify]');
    for (var i = 0; i < roots.length; i++) bell(roots[i]);
    var pages = document.querySelectorAll('[data-notify-push-page]');
    for (var j = 0; j < pages.length; j++) pushBox(pages[j], configOf(pages[j]));
    var first = roots[0] || pages[0];
    if (first) {
      var cfg = configOf(first);
      var forms = document.querySelectorAll('form[data-notify-logout]');
      for (var k = 0; k < forms.length; k++) logout(forms[k], cfg);
      // Register the service worker early: the message arrives even if the
      // tab is closed.
      if (canPush && cfg.key && Notification.permission === 'granted') sw();
    }
  }

  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', init);
  else init();
})();
