package app

import (
	"os"

	"github.com/exa-pub/grokbot-tunnel/internal/adapter/oauth"
	"github.com/exa-pub/grokbot-tunnel/internal/pkg/envvar"
)

func backendURL() string {
	return envvar.Get("SAND_BACKEND_URL", envvar.Get("CURSOR_API_BASE_URL", "https://api2.cursor.sh"))
}

// websiteURL is the site with the login page, like the desktop's cI: the
// configured one, else cursor.com, or https://localhost:4443 for the
// development auth flow (devAuthFlow).
func websiteURL(dev bool) string {
	fallback := "https://cursor.com"
	if dev {
		fallback = "https://localhost:4443"
	}
	return envvar.Get("SAND_CURSOR_WEBSITE_URL", envvar.Get("CURSOR_WEBSITE_URL", fallback))
}

// devAuthFlow reports whether logins with the backend at base use the
// development auth flow, as the desktop decides it since 1.6:
// SAND_DEV_AUTH_FLOW, else the backend (see oauth.DevAuthFlow).
func devAuthFlow(base string) bool { return oauth.DevAuthFlow(base, os.Getenv("SAND_DEV_AUTH_FLOW")) }

// releasesURL is the repository releases are fetched from; empty means
// GitHub. Tests point it at a fake.
func releasesURL() string { return envvar.Get("GROKBOT_TUNNEL_RELEASES_URL", "") }
