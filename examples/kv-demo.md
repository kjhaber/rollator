---
rollator:
  timeout: 30s
  redact: [KV_TOKEN]
---
# Demo: kv, a toy key-value store

`kv` (`examples/kv.sh`) stores keys as files under `$KV_STORE`. Setup also serves the store over HTTP with Python's static file server, so the demo can show a running service too. The demo shows each kind of step rollator knows: snapshots, assertions, an expected failure, a step with no checks, a manual step, a command stopped with Ctrl-C, advice for when a command fails, a slow step left out of run-all, and a masked secret.

Needs: `bash`, `jq`, `curl`, `python3`. Run it from the rollator repo root: `rollator step examples/kv-demo.md`.

The pieces, which the stepper draws with `v`, marking the ones each step works on:

```mermaid
graph TD
shell[demo shell] -->|kv| kv[kv.sh]
shell -->|curl| http[HTTP server]
kv --> store[(store dir)]
http --> store
http --> log[http.log]
```

## Setup

A scratch directory, `kv` on the PATH, a token kept in a file, and an HTTP server on a free port. Running Setup again first tidies up after the last run.

```sh
[ -n "${HTTP_PID-}" ] && { kill "$HTTP_PID" 2>/dev/null; wait "$HTTP_PID" 2>/dev/null; }
[ -n "${T-}" ] && rm -rf "$T"
export T=$(mktemp -d "${TMPDIR:-/tmp}/kv-demo.XXXXXX")
mkdir -p "$T/bin" "$T/www"
cp examples/kv.sh "$T/bin/kv" && chmod +x "$T/bin/kv"
export PATH="$T/bin:$PATH" KV_STORE="$T/www/store"
(umask 077; echo s3cr3t-demo-token > "$T/token")
export KV_TOKEN=$(cat "$T/token")
python3 -u -m http.server 0 --bind 127.0.0.1 --directory "$T/www" > "$T/http.log" 2>&1 &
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

## 1. Store and read a key

`kv set` confirms each write, and `kv get` prints the value back.

```sh {name=set-get highlight=kv,store}
kv set greeting "hello, world"
kv set colour teal
kv get greeting
```

```expect
stored greeting
stored colour
hello, world
```

## 2. List keys as JSON

`kv list` prints one JSON object: how many keys there are, and their names in order.

```sh {name=list highlight=kv}
kv list
```

```assert
stdout jq '.count == 2'
stdout jq '.keys == ["colour", "greeting"]'
```

## 3. A missing key is an error

`kv get` on a key that doesn't exist exits 1, says why on stderr, and prints nothing on stdout.

```sh {name=missing highlight=kv}
kv get nope
```

```assert
exit 1
stderr == "kv: no such key: nope"
stdout == ""
```

## 4. Stats, with wildcards

`kv stats` names the store's path and prints a timestamp, both of which change from run to run. In the snapshot, `[..]` matches any text within a line, and a line of just `...` matches any number of lines (here, one line per key).

```sh {name=stats highlight=kv,store}
kv stats
```

```expect
store: [..]/www/store
keys: 2
...
checked: [..]Z
```

```assert
line 1 matches /^store: \//
```

## 5. The store is served over HTTP

A value set with `kv` can be fetched from the running server, and a missing key returns 404.

```sh {name=http highlight=http,store}
curl -s "$B/store/greeting"; echo
curl -s -o /dev/null -w "missing: %{http_code}\n" "$B/store/nope"
echo "browse: $B/store/"
```

```expect
hello, world
missing: 404
browse: http://127.0.0.1:[..]/store/
```

```if-fails timeout
The server isn't answering. Is it still running? `kill -0 "$HTTP_PID"` says; Setup starts it again.
```

## 6. Follow the server's log

`tail -f` runs until someone stops it. `{interrupt=1s}` presses Ctrl-C after a second, as a person would once they'd seen enough, and the exit status Ctrl-C causes doesn't count against the step.

```sh {name=log interrupt=1s highlight=log}
tail -f "$T/http.log"
```

```assert
stdout contains '"GET /store/greeting HTTP/1.1" 200'
stdout contains '"GET /store/nope HTTP/1.1" 404'
```

## 7. Look over the config

This step has no checks, so rollator marks it *unchecked*: it ran and exited 0, but a person should look at it. `kv config` prints the token, which is a bug in `kv`. Rollator masks it, because the demo lists `KV_TOKEN` under `redact`.

```sh {name=config}
kv config
```

## 8. Browse the store

A manual step: there is nothing to run. Open the `browse:` URL from step 5 in a browser and check that the listing shows `colour` and `greeting`. Then press `p` (pass) or `f` (fail) and add a note if something looks off.

## 9. Compact (slow)

`kv compact` takes about 5 seconds, so `excludeFromRunAll` keeps it out of `rollator run` unless you ask for it with `--include compact`. In the TUI it runs when you select it and press enter.

```sh {name=compact excludeFromRunAll=true}
kv compact
```

```expect
compacted 2 keys
```

## Cleanup

Stop the server and delete the scratch directory. This always runs: after a failure, and when you quit the TUI and say yes to running cleanup.

```sh
kill "$HTTP_PID" 2>/dev/null; wait "$HTTP_PID" 2>/dev/null
rm -rf "$T"
```
