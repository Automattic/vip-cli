package telemetry

import (
	"fmt"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"time"

	"github.com/Automattic/vip/internal/httpproxy"
	"github.com/Automattic/vip/internal/version"
)

// TracksClient posts analytics events to Automattic Tracks.
//
// Node parity: field names and prefix logic match src/lib/analytics/clients/tracks.ts.
//
// Addition vs Node: events[0][cli_binary_kind]=go-native is injected on every event
// per spec §9.3 for rollout adoption tracking.
//
// events[0][os_arch] matches Node's client_info.os_arch (os.arch()), using Node's
// architecture names.
type TracksClient struct {
	Endpoint  string
	UserID    string // if non-empty, used as-is
	IsVIP     func() bool
	GetUserID func() string // called lazily on first TrackEvent when UserID is empty
	UserType  string
	UserAgent string
	HTTP      *http.Client
}

// goarch is the architecture reported as os_arch; tests override it.
var goarch = runtime.GOARCH

// nodeArchNames maps GOARCH values that Node's process.arch names differently.
var nodeArchNames = map[string]string{
	"amd64":    "x64",
	"386":      "ia32",
	"mipsle":   "mipsel",
	"mips64le": "mips64el",
	"ppc64le":  "ppc64",
}

// nodeArch returns Node's name for a GOARCH value.
func nodeArch(arch string) string {
	if name, ok := nodeArchNames[arch]; ok {
		return name
	}
	return arch
}

// resolveUserID returns UserID if set, otherwise calls GetUserID().
// Returns empty string when neither is configured.
func (c *TracksClient) resolveUserID() string {
	if c.UserID != "" {
		return c.UserID
	}
	if c.GetUserID != nil {
		return c.GetUserID()
	}
	return ""
}

// TrackEvent sends a single named event to Tracks.
// The event name is auto-prefixed with TracksEventPrefix ("vip_cli_") if not already present.
func (c *TracksClient) TrackEvent(name string, props map[string]any) error {
	if !strings.HasPrefix(name, TracksEventPrefix) {
		name = TracksEventPrefix + name
	}

	form := url.Values{}
	form.Set("commonProps[_ui]", c.resolveUserID())
	form.Set("commonProps[_ut]", c.UserType)
	form.Set("commonProps[_via_ua]", c.UserAgent)
	form.Set("events[0][_en]", name)
	// Spec §9.3: rollout adoption tracking — not present in Node binary.
	form.Set("events[0][cli_binary_kind]", "go-native")
	form.Set("events[0][os_arch]", nodeArch(goarch))
	for k, v := range props {
		form.Set(fmt.Sprintf("events[0][%s]", k), fmt.Sprint(v))
	}

	// These describe the executable, independent of command-specific props.
	form.Set("events[0][cli_version]", version.Version)
	form.Set("events[0][cli_runtime]", "go")
	form.Set("events[0][cli_runtime_version]", strings.TrimPrefix(runtime.Version(), "go"))
	// Logout emits after deleting the session. The lazy lookup still holds
	// the old credential, which must never be sent again.
	isVIP := name != TracksEventPrefix+"logout_command_execute" && c.IsVIP != nil && c.IsVIP()
	form.Set("events[0][is_vip]", fmt.Sprint(isVIP))
	osName := runtime.GOOS
	if osName == "windows" {
		osName = "win32"
	}
	form.Set("events[0][os_name]", osName)
	form.Set("events[0][os_version]", osRelease())
	req, err := http.NewRequest("POST", c.Endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", c.UserAgent)

	httpClient := c.HTTP
	if httpClient == nil {
		// A bare &http.Client{} inherits http.DefaultTransport's proxy policy,
		// which is the inverse of Node's. See internal/httpproxy.
		httpClient = httpproxy.ClientWithTimeout(5 * time.Second)
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}
