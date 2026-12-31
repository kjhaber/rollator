// ==UserScript==
// @name         Rollator browser bridge
// @namespace    rollator
// @version      1
// @description  Lets a rollator demo drive this tab. The stepper shows each action before it runs.
//@@MATCHES@@
// @connect      127.0.0.1
// @grant        GM_xmlhttpRequest
// @grant        unsafeWindow
// @run-at       document-idle
// @noframes
// ==/UserScript==

// The bridge runs only while a demo with `browser: true` runs. The rest of
// the time this script finds nothing listening and checks again every few
// seconds; it does nothing else.
(function () {
  'use strict';
  var BRIDGE = 'http://127.0.0.1:@@PORT@@';
  var TOKEN = '@@TOKEN@@';

  // One id per tab, kept across page loads (per origin: sessionStorage).
  var tab = null;
  try { tab = sessionStorage.getItem('rollator-tab'); } catch (e) {}
  if (!tab) {
    tab = Math.random().toString(36).slice(2) + Date.now().toString(36);
    try { sessionStorage.setItem('rollator-tab', tab); } catch (e) {}
  }
  var load = Math.random().toString(36).slice(2);
  var leaving = false;
  var warned = false;
  window.addEventListener('pagehide', function () { leaving = true; });

  // Whether an action started a navigation: a click on a link or a submit
  // button, or a handler that sets location. The Navigation API says so
  // during the click itself; beforeunload is the fallback.
  var started = false;
  if (window.navigation && window.navigation.addEventListener) {
    window.navigation.addEventListener('navigate', function (e) {
      if (!e.hashChange && !e.downloadRequest) started = true;
    });
  }
  window.addEventListener('beforeunload', function () { started = true; });

  async function clicked(el) {
    started = false;
    el.click();
    await sleep(50); // let a navigation the click caused begin
    return started ? { ok: true, navigating: true } : { ok: true };
  }

  function info(extra) {
    var o = {
      tab: tab, load: load, url: location.href, title: document.title,
      focused: document.hasFocus(), visible: document.visibilityState === 'visible'
    };
    for (var k in extra) o[k] = extra[k];
    return o;
  }

  function send(path, body, timeout) {
    return new Promise(function (resolve) {
      GM_xmlhttpRequest({
        method: 'POST', url: BRIDGE + path, data: JSON.stringify(body), timeout: timeout || 30000,
        headers: { 'Content-Type': 'application/json', 'X-Rollator-Token': TOKEN },
        onload: function (r) { resolve({ status: r.status, text: r.responseText }); },
        onerror: function () { resolve({ status: 0 }); },
        ontimeout: function () { resolve({ status: 0 }); }
      });
    });
  }

  function sleep(ms) { return new Promise(function (r) { setTimeout(r, ms); }); }

  function one(sel) {
    var el = document.querySelector(sel);
    if (!el) throw new Error('no element matches ' + sel);
    return el;
  }

  async function waitFor(sel, ms) {
    var end = Date.now() + ms;
    for (;;) {
      if (document.querySelector(sel)) return;
      if (Date.now() >= end) throw new Error('no element matched ' + sel + ' within ' + (ms / 1000).toFixed(1) + 's');
      await sleep(50);
    }
  }

  // As typing would: through the value setter frameworks watch, then the
  // events they listen for.
  function setValue(el, text) {
    el.focus();
    var d = null;
    for (var p = Object.getPrototypeOf(el); p && !d; p = Object.getPrototypeOf(p)) {
      d = Object.getOwnPropertyDescriptor(p, 'value');
    }
    if (d && d.set) d.set.call(el, text); else el.value = text;
    el.dispatchEvent(new Event('input', { bubbles: true }));
    el.dispatchEvent(new Event('change', { bubbles: true }));
  }

  // The page's own window, where its globals live, when the userscript
  // manager sandboxes this script.
  var page = typeof unsafeWindow !== 'undefined' ? unsafeWindow : window;

  async function run(c) {
    var a = c.args || [];
    switch (c.op) {
      case 'goto': {
        var to = new URL(a[0], location.href);
        var here = new URL(location.href);
        if (to.hash && to.href.split('#')[0] === here.href.split('#')[0] && to.hash !== here.hash) {
          location.hash = to.hash; // no new page
          return { ok: true, value: location.href };
        }
        return { ok: true, navigating: true, value: to.href, go: to.href };
      }
      case 'url': return { ok: true, value: location.href };
      case 'title': return { ok: true, value: document.title };
      case 'click': return clicked(one(a[0]));
      case 'type': setValue(one(a[0]), a[1]); return { ok: true };
      case 'wait': await waitFor(a[0], Math.max(0, (c.timeout_ms || 10000) - 500)); return { ok: true };
      case 'text': return { ok: true, value: one(a[0]).innerText };
      case 'html': return { ok: true, value: one(a[0]).outerHTML };
      case 'count': return { ok: true, value: String(document.querySelectorAll(a[0]).length) };
      case 'eval': {
        var v = await page.eval(a[0]);
        var s = v === undefined ? 'undefined' : page.JSON.stringify(v);
        return { ok: true, value: s === undefined ? String(v) : s };
      }
    }
    return { ok: false, error: 'unknown action ' + c.op };
  }

  function report(r) {
    if (r.status === 403 && !warned) {
      warned = true;
      console.warn('rollator: the bridge refused this userscript\'s token. Reinstall it: rollator browser userscript');
    }
  }

  async function loop() {
    var backoff = 0;
    while (!leaving) {
      var r = await send('/poll', info({}), 40000);
      if (leaving) return;
      if (r.status === 204) { backoff = 0; continue; }
      if (r.status !== 200) {
        report(r);
        backoff = Math.min(5000, backoff + 1000);
        await sleep(backoff);
        continue;
      }
      backoff = 0;
      var c;
      try { c = JSON.parse(r.text); } catch (e) { continue; }
      var res;
      try {
        res = await run(c);
      } catch (e) {
        res = { ok: false, error: String((e && e.message) || e) };
      }
      var go = res.go;
      delete res.go;
      await send('/result', info({ id: c.id, result: res }));
      if (go) { location.assign(go); return; }
    }
  }

  ['focus', 'blur'].forEach(function (ev) {
    window.addEventListener(ev, function () { send('/state', info({})); });
  });
  document.addEventListener('visibilitychange', function () { send('/state', info({})); });
  loop();
})();
