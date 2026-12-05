# Copyquay

Copyquay syncs your clipboard across devices on your Tailscale tailnet. The desktop agent syncs text and images automatically on macOS, Windows, and Linux. The installable web app sends and copies text, links and images on Android, iOS and desktop browsers.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/desktop-dark.png">
  <img src="docs/images/desktop-light.png" alt="Copyquay in a desktop browser: the clipboard history on the left, the selected clip in full on the right, and which devices have already copied it.">
</picture>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/images/phone-dark.png">
    <img src="docs/images/phone-light.png" width="300" alt="Copyquay installed on a phone: the latest clip at the top, the history below, and buttons to send the clipboard or copy the latest clip.">
  </picture>
</p>

<sub>Screenshots use example clips and device names.</sub>

Copyquay works with Tailscale and is independent of Tailscale Inc.

## Privacy and access

The hub joins your tailnet as its own node and accepts HTTPS connections through Tailscale. There is no Copyquay account or Copyquay server. Every request, including requests for the app and its share endpoint, is checked against the caller's Tailscale identity. The app makes no third-party requests.

What you should know:

- **Passwords are skipped only where detectable.** The agent skips content the copying app marks as sensitive (concealed pasteboard types on macOS, clipboard history and cloud clipboard exclusions on Windows, KDE's password manager hint on Linux). By default it also skips copies made while a common password manager is focused, on macOS, Windows and X11. Wayland can't report the focused app. Anything else you copy, a password included, stays in the history for 24 hours and reaches your other computers. Prefer your password manager's autofill.
- **Only your devices by default.** The hub accepts devices that belong to the Tailscale user who set it up. Anyone you let in with `--allow` or `--allow-tailnet` can read the history and write into the clipboard of every computer running the agent.
- **Memory only.** The hub keeps the history in memory, in plaintext, and loses it on restart. Only the Tailscale node state is stored on disk.
- **What Tailscale sees.** Traffic is end-to-end encrypted by WireGuard, but may pass through Tailscale's DERP relays when devices can't connect directly. The hub's HTTPS certificate makes its name, such as `copyquay.tail1234.ts.net`, visible in public certificate transparency logs. The hub doesn't upload diagnostic logs to Tailscale.

## Install

The full step-by-step guide is in [docs/install.md](docs/install.md) ([en español](docs/install.es.md)). In short:

1. In the Tailscale admin console, turn on MagicDNS and HTTPS certificates.
2. On an always-on machine, download `copyquay` from [Releases](https://github.com/northboundev/Copyquay/releases/latest) and run `copyquay serve`. Approve the login link it prints, and note the URL it shows, such as `https://copyquay.tail1234.ts.net`.
3. On each computer, run `copyquay agent --hub <that URL>`.
4. On each phone or tablet, open the URL with Tailscale connected and add it to the home screen.

On iPhone and iPad, set up [Copyquay shortcuts](docs/shortcuts.md) ([en español](docs/shortcuts.es.md)) to send and copy clips.

The hub keeps 50 unpinned clips for 24 hours by default (`--max-clips`, `--ttl`). Text is limited to 1 MiB and PNG, JPEG or WebP images to 10 MiB (`--max-image`).

To share the hub with other people, or to restrict it further with a tailnet grant, see [Restrict who can use it](docs/install.md#9-restrict-who-can-use-it).

Security details and how to report a vulnerability are in [SECURITY.md](SECURITY.md).

## How it compares

| Project | Desktop | Mobile | Network and storage |
| --- | --- | --- | --- |
| Copyquay | Automatic text and image sync | Installable web app and iOS Shortcuts for manual text and image sharing | Tailscale-only, self-hosted hub with in-memory history |
| [SyncClipboard](https://github.com/Jeric-X/SyncClipboard/blob/master/README_EN.md) | Text, images, files, and history | Android client and iOS Shortcuts | Self-hosted server or compatible storage |
| [UniClipboard](https://github.com/UniClipboard/UniClipboard) | Text, images, and files | Android and iOS companion apps | Peer-to-peer desktop sync with mobile connection options |
| [Taildrop](https://tailscale.com/docs/features/taildrop) | Manual file transfers | Native Tailscale file sharing | Transfers between your own Tailscale devices |

## Development

Use a separate dev build to exercise the app with fake identities on loopback.

```sh
go vet ./...
go test ./...
go test -tags dev ./...
CGO_ENABLED=0 go build -tags dev -o copyquay-dev ./cmd/copyquay
./copyquay-dev serve --dev-listen 127.0.0.1:7477
```

Open `http://127.0.0.1:7477`. For API tests, set `X-Dev-Node` to a synthetic device name. The browser defaults to `dev-browser`. Release binaries exclude the dev listener.

## Roadmap

- Native Android Quick Settings tile
- Encrypted persistence

## License

[MIT](LICENSE)
