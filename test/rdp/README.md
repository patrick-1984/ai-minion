# RDP interoperability fixture

The fixture uses FreeRDP 3 to serve a generated 320×240 desktop on IPv4 loopback. It creates private, temporary credentials and two self-signed certificates. The desktop has fixed checkerboard pixels and responds to pointer, keyboard and text clipboard messages by changing small regions.

On Linux with a C compiler, pkg-config, OpenSSL and the Ubuntu `freerdp3-dev` package, run the product driver checks from a fresh fixture.

```sh
./test/rdp/run.sh
```

The runner exercises TLS bitmap connections, certificate replacement at the same endpoint, NLA with clipboard disabled, NLA with the dynamic graphics channel and its frame acknowledgement, and fresh clipboard reads after non-text or empty offers. It reads private test inputs from files and outputs test status and fixture event names.

To exercise an enrolled Worker, Hub permissions and clipboard relay through two
synthetic desktops, run the opt-in end-to-end test. It starts a private tmux
server and generates its own fixture files.

```sh
MINION_RDP_E2E=1 go test -race -tags 'tmux e2e' ./test/e2e -run '^TestRDPDesktop' -count=1
```

For an interactive test, build and start a fixture in a new private state directory.

```sh
fixture_work="$(mktemp -d)"
./test/rdp/build.sh "$fixture_work/bin"
./test/rdp/prepare.sh "$fixture_work/state" "$fixture_work/bin"
./test/rdp/serve.sh nla "$fixture_work/state" 0 first "$fixture_work/bin"
```

The fixture emits `ready PORT`. Connect to `127.0.0.1:PORT` as `fixture`. The generated password lives in the state directory's `password` file. The certificate is `first.crt`. Start the listener on the same assigned port with `replacement` after closing it to exercise a changed server identity. Use `tls` for TLS authentication or set `MINION_FIXTURE_GFX=1` for dynamic graphics.

A click at (36, 36) changes the region beginning at (32, 32). Physical A changes (64, 32), the Greek capital omega changes (96, 32), the clipboard round trip changes (128, 32), and supplementary Unicode changes (160, 32). Each change covers 16×16 pixels. Set `MINION_FIXTURE_DESTINATION=1` for the receiving desktop in a clipboard relay test. Its seed and acknowledgement have distinct synthetic text. Set `MINION_RDP_FIXTURE_CLIP_STATES` to `nontext` or `empty` to exercise an intermediate clipboard offer followed by fresh text.

Stop the listener and remove the temporary directory when the test ends.
