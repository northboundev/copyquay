# Copyquay

Copyquay syncs your clipboard across devices on your Tailscale tailnet. The desktop agent syncs text automatically on macOS, Windows, and Linux. The installable web app sends and copies text, links, and images on Android, iOS, and desktop browsers.

Copyquay works with Tailscale and is independent of Tailscale Inc.

## Privacy and access

The hub joins your tailnet as its own node and accepts HTTPS connections through Tailscale. There is no Copyquay account or hosted relay. Every request, including requests for the app and its share endpoint, is checked against the caller's Tailscale identity. The app makes no third-party requests.

Anyone who can reach the hub under your tailnet policy and passes its optional allowlist can read and modify the shared history. The hub keeps that history in memory, including pinned clips, and loses it on restart. Tailscale node state is stored on disk. The clipboard payload is available in plaintext to the running hub.

## Quick start

1. Enable MagicDNS and HTTPS certificates in your tailnet. Build the binary with Go 1.27.4 or newer. On Windows, use `copyquay.exe` as the output filename.

   ```sh
   CGO_ENABLED=0 go build -o copyquay ./cmd/copyquay
   ```

2. Start the hub on the machine that will keep the history.

   ```sh
   ./copyquay serve
   ```

   On first run, open the printed Tailscale login URL and approve the node. Automated setup can supply `TS_AUTHKEY` through the environment. The hub prints its own HTTPS URL when ready. The default node name is `copyquay`. Use `--hostname` to change it and `--state-dir` to override the `copyquay` folder in the OS user configuration directory.

3. On each desktop, connect to the same tailnet with the system Tailscale app and point the agent at the URL printed by the hub.

   ```sh
   ./copyquay agent --hub https://copyquay.example.ts.net
   ```

   On Linux, run the agent from your desktop session and install `xclip` or `xsel` for X11, or `wl-clipboard` for Wayland. Use `--send-only` or `--receive-only` to sync in one direction.

4. On mobile, connect Tailscale and open the hub URL. In Chrome on Android, open the browser menu and select **Install app** or **Add to Home screen**. In Safari on iOS, use **Share → Add to Home Screen**. Use **Copy here** and **Send my clipboard** while the app is open. If the browser restricts clipboard reads, paste into the dialog. On Android browsers that support Web Share Target, you can share text, a link, or one supported image directly to the installed app. On iOS, open Copyquay and use the paste flow.

The hub defaults to 50 unpinned clips and a 24-hour lifetime. Adjust these with `--max-clips` and `--ttl`. Text is limited to 1 MiB. PNG, JPEG, and WebP images are limited to 10 MiB by default, configurable in bytes with `--max-image`.

## Limit access in your tailnet

Grant only your intended users access to TCP 443 on the hub. Merge this example into your tailnet policy, replace the example login, and assign `tag:copyquay` to the hub. Grants are additive, so review existing rules that also match the hub. [Tailscale grants reference](https://tailscale.com/docs/reference/syntax/grants)

```json
{
  "groups": {
    "group:copyquay-users": ["user@example.test"]
  },
  "tagOwners": {
    "tag:copyquay": ["autogroup:admin"]
  },
  "grants": [
    {
      "src": ["group:copyquay-users"],
      "dst": ["tag:copyquay"],
      "ip": ["tcp:443"]
    }
  ]
}
```

Repeat `--allow` for any combination of short MagicDNS node names, device tags, and Tailscale user logins. A caller must match at least one entry when the list is set. With no entries, the tailnet policy determines which members can reach the hub.

```sh
./copyquay serve --allow laptop --allow tag:clipboard-client --allow user@example.test
```

## How it compares

| Project | Desktop | Mobile | Network and storage |
| --- | --- | --- | --- |
| Copyquay | Automatic text sync | Installable web app with manual text and image sharing | Tailscale-only, self-hosted hub with in-memory history |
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
- iOS Shortcut
- Image sync in the desktop agent
- Encrypted persistence

## License

[MIT](LICENSE)
