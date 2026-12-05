# Install Copyquay

This guide takes you from nothing to a clipboard shared between your computers and phones. It takes about 15 minutes.

[Leer en español](install.es.md)

## Contents

1. [How the pieces fit](#1-how-the-pieces-fit)
2. [Before you start](#2-before-you-start)
3. [Prepare your tailnet](#3-prepare-your-tailnet)
4. [Get the binary](#4-get-the-binary)
5. [Start the hub](#5-start-the-hub)
6. [Keep the hub running](#6-keep-the-hub-running)
7. [Connect your computers](#7-connect-your-computers)
8. [Install the app on your phone or tablet](#8-install-the-app-on-your-phone-or-tablet)
9. [Restrict who can use it](#9-restrict-who-can-use-it)
10. [Everyday use](#10-everyday-use)
11. [Update](#11-update)
12. [Troubleshooting](#12-troubleshooting)
13. [Uninstall](#13-uninstall)

> **Before you start: passwords.** The agent skips clipboard content marked as sensitive where the desktop exposes that marker, and it excludes common password managers when it can identify the focused app. A password copied without either safeguard can still reach the history and your other computers. Prefer your password manager's autofill.

## 1. How the pieces fit

Copyquay is a single program, `copyquay`, that runs in two modes.

| Piece | Command | Where it runs | What it does |
| --- | --- | --- | --- |
| Hub | `copyquay serve` | One always-on machine: a home server, a Raspberry Pi, a desktop that stays on | Keeps the shared history and serves the web app |
| Agent | `copyquay agent` | Each Mac, Windows or Linux computer | Sends what you copy to the hub and puts what other devices copy into your clipboard, automatically |
| Web app | Open the hub URL | iPhone, iPad, Android, any browser | Shows the history. Copy any item with one tap, or send what you have |

The hub joins your tailnet as its own device, named `copyquay` by default. Nothing is reachable from the internet, and there is no account or cloud service.

## 2. Before you start

You need:

- A [Tailscale](https://tailscale.com) account. The free Personal plan is enough.
- Tailscale installed and signed in on every device you want to use, all on the same tailnet.
- Admin access to that tailnet, for step 3.
- One machine that stays on to run the hub. It can run macOS, Linux or Windows on amd64 or arm64.

On Linux computers that run the agent, also install a clipboard tool:

```sh
# Wayland (most recent desktops)
sudo apt install wl-clipboard
# X11
sudo apt install xclip
```

Use your distribution's package manager if it isn't apt.

## 3. Prepare your tailnet

The web app needs HTTPS, because browsers only allow clipboard access on secure pages. Tailscale provides certificates for free.

1. Open the [DNS page](https://login.tailscale.com/admin/dns) of the Tailscale admin console.
2. Under **MagicDNS**, select **Enable MagicDNS** if it is off.
3. Under **HTTPS Certificates**, select **Enable HTTPS**.

Your tailnet now has a name like `tail1234.ts.net`, shown on the same page. The hub will be at `https://copyquay.tail1234.ts.net`.

> HTTPS certificates are published in a public certificate transparency log, so the name `copyquay.tail1234.ts.net` becomes public. The hub itself stays reachable only from your tailnet.

## 4. Get the binary

### Option A: download a release

1. Open the [Releases page](https://github.com/northboundev/Copyquay/releases/latest).
2. Download the file for each machine:

   | System | File |
   | --- | --- |
   | Mac with Apple silicon (M1 or newer) | `copyquay-darwin-arm64` |
   | Mac with Intel | `copyquay-darwin-amd64` |
   | Linux, 64-bit PC | `copyquay-linux-amd64` |
   | Linux on Raspberry Pi 4/5 or other ARM | `copyquay-linux-arm64` |
   | Windows | `copyquay-windows-amd64.exe` |

3. Check the file against `SHA256SUMS` from the same release. Don't skip this: it proves the download wasn't altered. The command must print `OK` for your file:

   ```sh
   sha256sum -c SHA256SUMS --ignore-missing   # Linux
   shasum -a 256 -c SHA256SUMS --ignore-missing   # macOS
   ```

4. Rename it to `copyquay` (`copyquay.exe` on Windows) and put it somewhere permanent.

   On macOS and Linux:

   ```sh
   mkdir -p ~/.local/bin
   mv ~/Downloads/copyquay-* ~/.local/bin/copyquay
   chmod +x ~/.local/bin/copyquay
   ```

   On macOS, the binary isn't signed, so Gatekeeper blocks it the first time. Clear the download flag once:

   ```sh
   xattr -d com.apple.quarantine ~/.local/bin/copyquay
   ```

   On Windows, create `C:\Users\<you>\Copyquay\` and move `copyquay.exe` there.

5. Check that it runs:

   ```sh
   ~/.local/bin/copyquay version
   ```

### Option B: build from source

Install [Go](https://go.dev/dl/) 1.27.4 or newer, then:

```sh
git clone https://github.com/northboundev/Copyquay.git
cd Copyquay
CGO_ENABLED=0 go build -trimpath -tags ts_omit_logtail,ts_omit_peerapiserver -ldflags "-s -w" -o copyquay ./cmd/copyquay
```

The two tags turn off Tailscale's diagnostic log upload and its peer API listener, which Copyquay doesn't need. Release binaries are built the same way. On Windows, use `-o copyquay.exe`. To build for another system, set `GOOS` and `GOARCH`, for example `GOOS=darwin GOARCH=arm64`.

## 5. Start the hub

On the always-on machine:

```sh
~/.local/bin/copyquay serve
```

1. The first time, it prints a Tailscale login link that starts with `https://login.tailscale.com/`. Open that link in any browser and approve the new device.
2. When it's ready, it prints the hub URL, for example `https://copyquay.tail1234.ts.net`. Write it down. You will use it on every device.
3. Open that URL in a browser on a device in your tailnet. You should see the Copyquay app with an empty history.

The first visit can take a few seconds while Tailscale issues the certificate.

The hub stores its Tailscale identity in a `copyquay` folder inside your user configuration directory, so later starts don't ask you to sign in again. It keeps the clipboard history only in memory: restarting the hub clears it, pinned items included.

Useful options:

| Option | Default | Meaning |
| --- | --- | --- |
| `--hostname` | `copyquay` | Device name in your tailnet, and the first part of the URL |
| `--state-dir` | OS config dir + `/copyquay` | Where the Tailscale identity is stored |
| `--max-clips` | `50` | Unpinned items kept in history |
| `--ttl` | `24h` | How long unpinned items are kept |
| `--max-image` | `10485760` | Maximum image size in bytes (10 MiB) |
| `--max-bytes` | `268435456` | Total memory for the history, pinned items included, in bytes (256 MiB) |
| `--allow` | none | Limit access, see [step 9](#9-restrict-who-can-use-it) |
| `--allow-tailnet` | off | Accept every device your tailnet policy allows, not just your own |

For unattended setup, create a one-off [auth key](https://login.tailscale.com/admin/settings/keys) with a short expiry, and pass it without leaving it in your shell history:

```sh
read -rs TS_AUTHKEY && export TS_AUTHKEY   # paste the key, then press Enter
~/.local/bin/copyquay serve
unset TS_AUTHKEY
```

The key is only needed the first time. Don't store it in scripts or service files.

## 6. Keep the hub running

Stop the hub you started in step 5 with Ctrl+C, then set it up to start on its own.

### Linux (systemd)

1. Create `~/.config/systemd/user/copyquay.service`:

   ```ini
   [Unit]
   Description=Copyquay hub
   After=network-online.target

   [Service]
   ExecStart=%h/.local/bin/copyquay serve
   Restart=on-failure
   RestartSec=5
   NoNewPrivileges=yes
   PrivateTmp=yes

   [Install]
   WantedBy=default.target
   ```

2. Enable it, and let it run without an open session:

   ```sh
   systemctl --user daemon-reload
   systemctl --user enable --now copyquay
   sudo loginctl enable-linger "$USER"
   ```

3. The service uses the same state folder as step 5, so it signs in on its own. If it ever asks again, find the login link in the log:

   ```sh
   journalctl --user -u copyquay -f
   ```

### macOS (launchd)

Create `~/Library/LaunchAgents/dev.copyquay.hub.plist`, replacing `YOU` with your macOS username:

```xml
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>dev.copyquay.hub</string>
  <key>ProgramArguments</key>
  <array>
    <string>/Users/YOU/.local/bin/copyquay</string>
    <string>serve</string>
  </array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
  <key>StandardErrorPath</key><string>/Users/YOU/Library/Logs/copyquay-hub.log</string>
</dict>
</plist>
```

Load it with `launchctl load ~/Library/LaunchAgents/dev.copyquay.hub.plist`. The log is in `~/Library/Logs/copyquay-hub.log`.

### Windows

Run this once in PowerShell, replacing the path if you put the file elsewhere. It doesn't need an administrator window:

```powershell
$action = New-ScheduledTaskAction -Execute "$env:USERPROFILE\Copyquay\copyquay.exe" -Argument "serve"
$trigger = New-ScheduledTaskTrigger -AtLogOn -User $env:USERNAME
$settings = New-ScheduledTaskSettingsSet -ExecutionTimeLimit ([TimeSpan]::Zero) -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -RestartCount 3 -RestartInterval (New-TimeSpan -Minutes 1)
Register-ScheduledTask -TaskName "Copyquay hub" -Action $action -Trigger $trigger -Settings $settings
```

## 7. Connect your computers

Do this on every Mac, Windows or Linux computer that should sync automatically. Tailscale must be running and signed in to the same tailnet.

1. Get the binary as in [step 4](#4-get-the-binary).
2. Start the agent with the URL from step 5:

   ```sh
   ~/.local/bin/copyquay agent --hub https://copyquay.tail1234.ts.net
   ```

3. Copy some text. It appears at the top of the web app within a second or two. Copy something on another device, and it is ready to paste here.

The agent syncs text and PNG or JPEG images. When an app offers text and a picture together, as spreadsheets, word processors and file managers do, the agent sends the text. It sends the picture only when there is no text or the text is just the image's web address or file name. It pastes incoming images as PNG and converts native clipboard bitmaps to PNG on macOS and Windows. Images can be up to 40 megapixels and 16,384 pixels per side. The agent accepts up to 10 MiB per image, and a hub configured with a smaller limit can reject an upload. WebP images sent from the web app stay in the history, but the agent doesn't paste them.

- **macOS and Windows** use the system clipboard and need no extra tools.
- **Linux** needs `wl-clipboard` on Wayland or `xclip` on X11 for images. X11 also needs `xprop` to identify the focused app, usually provided by the `x11-utils` package on Debian and Ubuntu.

The agent never sends content that the copying app marks as sensitive: the concealed or transient pasteboard types on macOS, the clipboard history and cloud clipboard exclusions on Windows, and KDE's password manager hint on Linux. By default, it also skips copies made while a common password manager such as 1Password, Bitwarden, KeePass, KeePassXC, Dashlane, Proton Pass, Keychain Access or Enpass is focused. It checks the focused app on every poll and around each read, so a copy made just before switching away is skipped too. An app that copies without being focused can't be detected. Add `--ignore-app NAME` to exclude other apps. Repeat it or pass a comma-separated list such as `--ignore-app "Private Notes,ExampleVault"`. Names are matched case-insensitively against the app name or bundle ID on macOS, the executable name on Windows, or `WM_CLASS` on X11. Use `--no-default-ignores` to disable the built-in list. App exclusions are unavailable on Wayland, which doesn't tell the agent which app is focused.

A remote clip never replaces something you copied after it arrived. To tell a new copy from an unchanged clipboard, the agent uses the system's change counter on macOS and Windows, and the selection timestamp that `xclip` reports on X11. Wayland, `xsel` and X11 apps that don't report the timestamp offer no such counter. There, copying the same sensitive or excluded content again, or copying files without text, looks like no change, so an incoming clip that was already downloading can replace it. Copy it again after the clip arrives. For the same reason, content the agent didn't send, such as a password, isn't sent if you clear the clipboard and copy it again from another app.

When the hub pauses syncing, the agent stops sending local changes and applying incoming clips until the hub reports that the pause is over, either over its live connection or when the agent asks again at the scheduled end. The computer's own clock never ends a pause. Anything copied during the pause stays on this computer, because on resume the agent takes the current clipboard as its starting point. The same applies when the agent loses its connection to the hub: whatever you copy while it is disconnected, and any change still waiting to upload when the connection drops, is not sent after it reconnects. Copy it again to send it. On reconnecting, the agent still pastes the hub's newest clip if it hasn't received it yet. A failed upload is retried for about half a minute and then dropped.

To sync in only one direction, add `--send-only` (this computer sends but never receives) or `--receive-only` (it receives but never sends).

### Start the agent when you sign in

**macOS:** create `~/Library/LaunchAgents/dev.copyquay.agent.plist`, replacing `YOU` and the hub URL:

```xml
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>dev.copyquay.agent</string>
  <key>ProgramArguments</key>
  <array>
    <string>/Users/YOU/.local/bin/copyquay</string>
    <string>agent</string>
    <string>--hub</string>
    <string>https://copyquay.tail1234.ts.net</string>
  </array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
  <key>StandardErrorPath</key><string>/Users/YOU/Library/Logs/copyquay-agent.log</string>
</dict>
</plist>
```

Then run `launchctl load ~/Library/LaunchAgents/dev.copyquay.agent.plist`.

**Linux:** the agent needs your desktop session to reach the clipboard. Create `~/.config/systemd/user/copyquay-agent.service`:

```ini
[Unit]
Description=Copyquay agent
PartOf=graphical-session.target
After=graphical-session.target

[Service]
ExecStart=%h/.local/bin/copyquay agent --hub https://copyquay.tail1234.ts.net
Restart=on-failure
RestartSec=5

[Install]
WantedBy=graphical-session.target
```

Then run `systemctl --user enable --now copyquay-agent`.

**Windows:** in PowerShell, with your hub URL:

```powershell
$action = New-ScheduledTaskAction -Execute "$env:USERPROFILE\Copyquay\copyquay.exe" -Argument "agent --hub https://copyquay.tail1234.ts.net"
$trigger = New-ScheduledTaskTrigger -AtLogOn -User $env:USERNAME
$settings = New-ScheduledTaskSettingsSet -ExecutionTimeLimit ([TimeSpan]::Zero) -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -RestartCount 3 -RestartInterval (New-TimeSpan -Minutes 1)
Register-ScheduledTask -TaskName "Copyquay agent" -Action $action -Trigger $trigger -Settings $settings
```

## 8. Install the app on your phone or tablet

Phones don't run the agent. Instead, you install the web app on the home screen, and it works like a regular app.

### iPhone and iPad

1. Open the Tailscale app and make sure it is connected.
2. Open the hub URL in **Safari**.
3. Tap the **Share** button, then **Add to Home Screen**, then **Add**.
4. Open Copyquay from the home screen.

To send what you copied on the iPhone, tap **Send clipboard**. iOS shows a small **Paste** button above it. Tap it to allow the read.

### Android

1. Open the Tailscale app and make sure it is connected.
2. Open the hub URL in **Chrome**.
3. Open the ⋮ menu and select **Install app** or **Add to Home screen**.
4. Open Copyquay from the home screen.

Once installed, Copyquay also appears in the Android share menu. Share text, a link or an image from any app straight to your other devices.

## 9. Restrict who can use it

Anyone who can use the hub can read the history and add to it, and anything added is written straight into the clipboard of every computer running the agent. A compromised device could, for example, leave a command ready to paste into your terminal. On sensitive computers, run the agent with `--send-only`.

By default, the hub only accepts devices that belong to the same Tailscale user who approved the hub in step 5. If all your devices are signed in with your own account, you don't need to change anything.

To let other people or tagged devices in, choose one of these:

- `--allow`, to name exactly who gets in. See [below](#with-the-hubs-allowlist).
- `--allow-tailnet`, to accept every device your tailnet policy lets reach the hub. Only use it together with a tailnet grant like the one below.

### With your tailnet policy (recommended)

1. Open [Access controls](https://login.tailscale.com/admin/acls) in the admin console.
2. Merge this into your policy, replacing the example login with yours:

   ```json
   {
     "groups": {
       "group:copyquay-users": ["you@example.com"]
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

3. In [Machines](https://login.tailscale.com/admin/machines), open the `copyquay` device, select **Edit ACL tags**, and add `tag:copyquay`.

If you tag the hub this way, it no longer belongs to a user, so it won't start until you also pass `--allow` or `--allow-tailnet`.

Grants only add access. If another rule, such as the default "allow all", already lets everyone reach every device, remove or narrow it. See the [grants reference](https://tailscale.com/docs/reference/syntax/grants).

### With the hub's allowlist

Tell the hub which devices, tags or users to accept. A caller must match at least one entry. When you pass `--allow`, it replaces the default "same user" rule, so include your own login too:

```sh
copyquay serve --allow my-laptop --allow tag:clipboard --allow you@example.com
```

Prefer tags and user logins over device names. A name entry follows the name: if you retire a device and another one later takes the same name, the new device gets access.

## 10. Everyday use

- **On a computer with the agent:** copy and paste as usual. Everything else happens on its own.
- **On a phone or tablet:** open Copyquay. The latest item is at the top. Tap **Copy latest**, or tap any item in the list to copy it.
- **Send from a phone:** tap **Send clipboard**. If the browser can't read the clipboard, a box opens. Paste your text or image into it and tap **Send**.
- **Images:** paste or drop an image into the web app on any device. Tap an image in the list to copy it.
- **Keep something:** items disappear after 24 hours. Pin them with the pin button, or with ⋯ on touch screens.
- **Search:** press Ctrl K or ⌘ K on a computer, or tap the search icon on a phone.
- **See your devices:** on a computer, the sidebar lists them. On a phone, the button at the top shows how many are online. Tap it for the full list.

## 11. Update

1. Download the new release, or pull and rebuild.
2. Replace the old binary in the same place.
3. Restart the hub and the agents:

   ```sh
   systemctl --user restart copyquay        # Linux hub
   launchctl kickstart -k gui/$(id -u)/dev.copyquay.agent   # macOS agent
   ```

Restarting the hub clears the history. Phones pick up the new app the next time it opens.

## 12. Troubleshooting

| Problem | Fix |
| --- | --- |
| The hub URL doesn't load | Check that Tailscale is connected on that device and that the hub is running. Wait a few seconds on the first visit. |
| The browser warns about the certificate, or the hub logs a certificate error | HTTPS certificates are off. Turn them on as in [step 3](#3-prepare-your-tailnet) and restart the hub. |
| "This device is not allowed to use this hub" | The device belongs to another Tailscale user or doesn't match `--allow`. Add its name, tag or user login with `--allow`. |
| The hub won't start and asks for `--allow` or `--allow-tailnet` | The hub is tagged, so there is no owner to compare against. Pass one of the two, as in [step 9](#9-restrict-who-can-use-it). |
| Linux agent: "clipboard unavailable" | Install `wl-clipboard` (Wayland) or `xclip` (X11), and run the agent inside your desktop session, not over SSH. |
| macOS: "cannot be opened because the developer cannot be verified" | Run `xattr -d com.apple.quarantine` on the binary, as in step 4. |
| iPhone: the icon has white corners or looks old | Delete Copyquay from the home screen and add it again from Safari. iOS caches the icon. |
| iPhone: "Send clipboard" opens a paste box | Safari didn't allow the read. Paste into the box and tap **Send**. |
| The history is empty after a restart | That's by design. The hub keeps history only in memory. |
| "Too large" | Text is limited to 1 MiB and images to 10 MiB. Raise the image limit with `--max-image`. |
| "Images must be at most 40 megapixels" | Very large images are rejected so they can't freeze phones. Scale the image down first. |
| "No room for this item" or "pin up to 100 clips" | The history is full of pinned items. Unpin or delete some, or raise `--max-bytes`. |

To see what the hub is doing, read its log: `journalctl --user -u copyquay` on Linux, or the log file from step 6 on macOS.

## 13. Uninstall

1. Stop and remove the services you created:

   ```sh
   systemctl --user disable --now copyquay copyquay-agent
   rm ~/.config/systemd/user/copyquay*.service
   ```

   On macOS, run `launchctl unload` on each plist and delete it. On Windows, run `Unregister-ScheduledTask -TaskName "Copyquay hub" -Confirm:$false`, and the same for `"Copyquay agent"`.

2. Delete the binary and the hub's state folder: the `--state-dir` you used, or `copyquay` inside your user configuration directory.
3. In [Machines](https://login.tailscale.com/admin/machines), remove the `copyquay` device.
4. On phones, delete the app from the home screen.
