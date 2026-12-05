package agent

import (
	"log"
	"strings"
)

var defaultIgnores = []string{
	"1Password", "1Password 7", "com.1password.1password", "com.agilebits.onepassword7",
	"Bitwarden", "com.bitwarden.desktop",
	"KeePass", "KeePass2", "KeePassXC", "org.keepassxc.keepassxc",
	"Dashlane", "com.dashlane.dashlanephonefinal", "com.dashlane.dashlane",
	"Proton Pass", "ProtonPass", "proton-pass", "me.proton.pass",
	"Keychain Access", "com.apple.keychainaccess",
	"Enpass", "in.sinew.enpass-mac",
	"Passwords", "com.apple.passwords",
}

type Options struct {
	Send, Receive    bool
	IgnoreApps       []string
	NoDefaultIgnores bool
}

type appFilter struct {
	names  map[string]bool
	focus  func() ([]string, error)
	warned bool
	last   bool // an excluded app was focused at the most recent sample
}

func newAppFilter(opts Options) appFilter {
	filter := appFilter{names: make(map[string]bool), focus: focusedApps}
	if !opts.NoDefaultIgnores {
		for _, name := range defaultIgnores {
			filter.names[appKey(name)] = true
		}
	}
	for _, list := range opts.IgnoreApps {
		for _, name := range strings.Split(list, ",") {
			if key := appKey(name); key != "" {
				filter.names[key] = true
			}
		}
	}
	return filter
}

func appKey(name string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(name)), ".exe")
}

// sample asks the system which applications are focused and reports whether
// one of them is excluded.
func (f *appFilter) sample() bool {
	if len(f.names) == 0 {
		f.last = false
		return false
	}
	return f.match(f.focus())
}

// match records a focus sample and reports whether it names an excluded app.
func (f *appFilter) match(apps []string, err error) bool {
	f.last = false
	if len(f.names) == 0 {
		return false
	}
	if err != nil || len(apps) == 0 {
		if !f.warned {
			log.Print("Focused application detection is unavailable. Application exclusions cannot be checked.")
			f.warned = true
		}
		return false
	}
	for _, name := range apps {
		if f.names[appKey(name)] {
			f.last = true
		}
	}
	return f.last
}
