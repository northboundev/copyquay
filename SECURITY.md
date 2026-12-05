# Security

## Report a vulnerability

Please report security issues privately through [GitHub security advisories](https://github.com/northboundev/Copyquay/security/advisories/new), not in public issues. Include the version (`copyquay version`), what you did, and what happened. You should get a first reply within a week.

## Security model

- The hub listens only on its Tailscale address, over HTTPS. It has no internet-facing listener.
- Every request, including the web app files and the event stream, is checked against the caller's Tailscale identity and the optional `--allow` list. Open event streams are rechecked periodically.
- Anyone who passes those checks can read, add, pin and delete clips. Restrict access with a tailnet grant, as described in [the install guide](docs/install.md#9-restrict-who-can-use-it).
- `--allow` entries that use a device name follow the name: if you retire a device and another one takes its name, the new one inherits access. Prefer tags or user logins.
- Clips are stored only in the hub's memory, in plaintext, and are lost on restart. Tailscale node state is stored on disk in the state directory. Protect that directory like a credential.
- The web app makes no third-party requests and is served with a strict Content Security Policy.
- Release binaries never include the loopback development listener, which only exists in builds with the `dev` tag.
