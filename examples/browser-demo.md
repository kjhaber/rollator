---
rollator:
  timeout: 30s
  browser: true
  pages: [greeter.pages.json]
---
# Demo: a greeter page, in your own browser

A small page served from a scratch directory: type a name, press Greet, and it greets you and keeps a list of who it greeted. The demo drives a tab of your everyday browser through the rollator userscript, so you watch each action happen, and the stepper shows each one before it runs.

Needs: `bash`, `python3`, and the userscript installed once in Tampermonkey (or another userscript manager): `rollator browser userscript > rollator.user.js`, then open that file from the manager's dashboard (in Tampermonkey: Utilities → Import from file). Run it from the rollator repo root: `rollator step examples/browser-demo.md`.

## Setup

The page, and an HTTP server on a free port. Running Setup again first tidies up after the last run.

```sh
[ -n "${HTTP_PID-}" ] && { kill "$HTTP_PID" 2>/dev/null; wait "$HTTP_PID" 2>/dev/null; }
[ -n "${T-}" ] && rm -rf "$T"
export T=$(mktemp -d "${TMPDIR:-/tmp}/browser-demo.XXXXXX")
cat > "$T/index.html" <<'EOF'
<!doctype html>
<title>Greeter</title>
<h1>Greeter</h1>
<form id="f"><input id="name" placeholder="your name"> <button id="greet">Greet</button></form>
<p id="out"></p>
<ul id="seen"></ul>
<script>
  var seen = [];
  document.getElementById('f').addEventListener('submit', function (e) {
    e.preventDefault();
    var name = document.getElementById('name').value;
    document.getElementById('out').textContent = 'Hello, ' + name + '!';
    seen.push(name);
    var li = document.createElement('li');
    li.textContent = name;
    document.getElementById('seen').appendChild(li);
  });
</script>
EOF
python3 -u -m http.server 0 --bind 127.0.0.1 --directory "$T" > "$T/http.log" 2>&1 &
HTTP_PID=$!
for _ in $(seq 50); do
  PORT=$(sed -n 's/.* port \([0-9]*\) .*/\1/p' "$T/http.log")
  [ -n "$PORT" ] && break
  sleep 0.1
done
export B="http://127.0.0.1:$PORT"
```

```if-fails
No port in `$T/http.log` means the server didn't start. Is `python3` on the PATH? `cat "$T/http.log"` says why.
```

## 1. Open the page

`goto GreeterApp` loads the app's location from `greeter.pages.json`, next to this demo (`$B/`, which Setup set). With no tab connected yet, it opens the page in your default browser and waits for the userscript to connect from it. After that, actions go to that tab. `o` in the stepper opens the URL this step prints.

```sh {name=open}
rollator browser goto GreeterApp --timeout 25s
rollator browser url
rollator browser title
rollator browser text h1
```

```expect
http://127.0.0.1:[..]/
Greeter
Greeter
```

```if-fails
"no browser tab connected within" means the userscript didn't run on the page. Is it installed and enabled, and does its `@match` cover `http://127.0.0.1/*`? `rollator browser userscript` makes one that does.
```

## 2. Greet someone

The actions name elements from `greeter.pages.json` (`GreeterPage.Name`, not `#name`), so the demo reads as what a person would do, and the tab checks that it is on the Greeter page before each one. `rollator browser pages` lists the names. `type` sets the field as typing would, so the page sees its input events. The click submits the form, and the page answers without loading a new one.

```sh {name=greet}
rollator browser type GreeterPage.Name 'Ada'
rollator browser click GreeterPage.Greet
rollator browser text GreeterPage.Output
```

```expect
Hello, Ada!
```

## 3. The page keeps a list

Two more greetings, then the list's length from the page, and the page's own state with `eval`.

```sh {name=list}
for n in Grace Edsger; do
  rollator browser type GreeterPage.Name "$n"
  rollator browser click GreeterPage.Greet
done
rollator browser count GreeterPage.Seen
rollator browser eval 'seen'
```

```expect
3
["Ada","Grace","Edsger"]
```

## 4. Look at the tab

Switch to the browser tab. It should say "Hello, Edsger!", with Ada, Grace and Edsger listed under it. If it's hidden, `o` on step 1 opens the page again (in a new tab: actions stay with the first one while it's open).

## Cleanup

Stop the server and delete the scratch directory. The browser tab stays open: close it yourself.

```sh
kill "$HTTP_PID" 2>/dev/null; wait "$HTTP_PID" 2>/dev/null
rm -rf "$T"
```
