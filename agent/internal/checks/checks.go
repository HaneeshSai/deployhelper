// Package checks answers "is this app actually working?": does the domain's
// DNS point at this server, is the service up and listening, does the HTTPS
// site answer. Each result says what is wrong and what to do about it.
package checks

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type Status string

const (
	OK   Status = "ok"
	Warn Status = "warn"
	Fail Status = "fail"
	Skip Status = "skip"
)

type Check struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Status     Status `json:"status"`
	Message    string `json:"message"`
	DurationMs int64  `json:"durationMs"`
}

// Resolver looks host names up; *net.Resolver satisfies it.
type Resolver interface {
	LookupHost(ctx context.Context, host string) ([]string, error)
}

// PublicResolver asks Cloudflare and Google directly, so a stale cache on this
// server doesn't hide a record you just added.
func PublicResolver() Resolver {
	return &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			d := net.Dialer{Timeout: 3 * time.Second}
			if c, err := d.DialContext(ctx, "udp", "1.1.1.1:53"); err == nil {
				return c, nil
			}
			return d.DialContext(ctx, "udp", "8.8.8.8:53")
		},
	}
}

type Checker struct {
	Resolver Resolver
	// HTTP is used for the public HTTPS check; Local for the app's own port.
	HTTP  *http.Client
	Local *http.Client
}

func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

func NewChecker() *Checker {
	return &Checker{
		Resolver: PublicResolver(),
		HTTP:     &http.Client{Timeout: 8 * time.Second, CheckRedirect: noRedirect},
		Local:    &http.Client{Timeout: 4 * time.Second, CheckRedirect: noRedirect},
	}
}

func timed(c Check, start time.Time) Check {
	c.DurationMs = time.Since(start).Milliseconds()
	return c
}

// ---- this server's public address ----

var cloudflare = mustCIDRs("173.245.48.0/20", "103.21.244.0/22", "103.22.200.0/22", "103.31.4.0/22", "141.101.64.0/18",
	"108.162.192.0/18", "190.93.240.0/20", "188.114.96.0/20", "197.234.240.0/22", "198.41.128.0/17",
	"162.158.0.0/15", "104.16.0.0/13", "104.24.0.0/14", "172.64.0.0/13", "131.0.72.0/22")

func mustCIDRs(list ...string) []*net.IPNet {
	var out []*net.IPNet
	for _, c := range list {
		_, n, err := net.ParseCIDR(c)
		if err != nil {
			panic(err)
		}
		out = append(out, n)
	}
	return out
}

func inAny(ip net.IP, nets []*net.IPNet) bool {
	for _, n := range nets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

var nonPublic = mustCIDRs("10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "100.64.0.0/10", "169.254.0.0/16", "127.0.0.0/8")

// InterfaceIPs returns the public IPv4 addresses configured on this machine.
func InterfaceIPs() []string {
	var out []string
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		ipn, ok := a.(*net.IPNet)
		if !ok {
			continue
		}
		if ip := ipn.IP.To4(); ip != nil && ip.IsGlobalUnicast() && !inAny(ip, nonPublic) {
			out = append(out, ip.String())
		}
	}
	return out
}

// IPDetector works out this server's public IPv4 address: from its network
// interfaces, or, on clouds that NAT the public address (AWS, Oracle), by
// asking an outside service. An override can be set for unusual setups.
type IPDetector struct {
	Override string
	Lookup   func(ctx context.Context) (string, error) // outside lookup; defaults to ipify

	mu    sync.Mutex
	cache []string
	at    time.Time
}

func ipify(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.ipify.org", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64))
	ip := strings.TrimSpace(string(b))
	if net.ParseIP(ip) == nil {
		return "", errors.New("unexpected reply")
	}
	return ip, nil
}

func (d *IPDetector) IPs(ctx context.Context) []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.Override != "" {
		return []string{d.Override}
	}
	if d.cache != nil && time.Since(d.at) < 10*time.Minute {
		return d.cache
	}
	ips := InterfaceIPs()
	if len(ips) == 0 {
		lookup := d.Lookup
		if lookup == nil {
			lookup = ipify
		}
		if ip, err := lookup(ctx); err == nil {
			ips = []string{ip}
		}
	}
	d.cache, d.at = ips, time.Now()
	return ips
}

// ---- DNS ----

func (c *Checker) DNS(ctx context.Context, domain string, serverIPs []string) Check {
	start := time.Now()
	res := Check{ID: "dns:" + domain, Label: "DNS for " + domain}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()

	answers, err := c.Resolver.LookupHost(ctx, domain)
	var v4 []string
	for _, a := range answers {
		if ip := net.ParseIP(a); ip != nil && ip.To4() != nil {
			v4 = append(v4, a)
		}
	}
	target := "this server"
	if len(serverIPs) > 0 {
		target = serverIPs[0]
	}

	switch {
	case err != nil && isNotFound(err) || len(v4) == 0 && err == nil:
		res.Status = Fail
		res.Message = fmt.Sprintf("No DNS record found yet. Add an A record for %s pointing to %s, then check again (it can take a few minutes to spread).", domain, target)
	case err != nil:
		res.Status = Warn
		res.Message = "Couldn't look the name up (" + err.Error() + "). Check again in a moment."
	case len(serverIPs) == 0:
		res.Status = Warn
		res.Message = fmt.Sprintf("Points to %s, but this server's public IP couldn't be detected to compare.", strings.Join(v4, ", "))
	case overlaps(v4, serverIPs):
		res.Status = OK
		res.Message = "Points to this server (" + strings.Join(v4, ", ") + ")."
	case allCloudflare(v4):
		res.Status = Warn
		res.Message = "Points to Cloudflare's proxy (" + strings.Join(v4, ", ") + "), not directly to this server. That's fine if you use Cloudflare on purpose; set its SSL mode to Full."
	default:
		res.Status = Fail
		res.Message = fmt.Sprintf("Points to %s, but this server is %s. Update the A record for %s.", strings.Join(v4, ", "), strings.Join(serverIPs, ", "), domain)
	}
	return timed(res, start)
}

func isNotFound(err error) bool {
	var dnsErr *net.DNSError
	return errors.As(err, &dnsErr) && dnsErr.IsNotFound
}

func overlaps(a, b []string) bool {
	set := map[string]bool{}
	for _, x := range b {
		set[x] = true
	}
	for _, x := range a {
		if set[x] {
			return true
		}
	}
	return false
}

func allCloudflare(ips []string) bool {
	for _, s := range ips {
		if ip := net.ParseIP(s); ip == nil || !inAny(ip, cloudflare) {
			return false
		}
	}
	return len(ips) > 0
}

// ---- HTTP ----

func isRefused(err error) bool {
	return errors.Is(err, errRefused) || strings.Contains(err.Error(), "connection refused")
}

var errRefused = errors.New("connection refused")

func isTLS(err error) bool {
	s := err.Error()
	var certErr *tls.CertificateVerificationError
	return errors.As(err, &certErr) || strings.Contains(s, "x509:") || strings.Contains(s, "tls:") || strings.Contains(s, "certificate")
}

func isTimeout(err error) bool {
	var ne net.Error
	return errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout())
}

// Port checks that something is listening on the app's own port and answers HTTP.
func (c *Checker) Port(ctx context.Context, port int, label string) Check {
	start := time.Now()
	res := Check{ID: fmt.Sprintf("port:%d", port), Label: label}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/", port), nil)
	resp, err := c.Local.Do(req)
	switch {
	case err != nil && isRefused(err):
		res.Status = Fail
		res.Message = fmt.Sprintf("Nothing is listening on port %d. The app isn't running, crashed on start, or listens on a different port.", port)
	case err != nil && isTimeout(err):
		res.Status = Warn
		res.Message = fmt.Sprintf("Port %d accepted the connection but didn't answer within 4 seconds.", port)
	case err != nil:
		res.Status = Fail
		res.Message = fmt.Sprintf("Port %d didn't answer HTTP: %v", port, err)
	case resp.StatusCode >= 500:
		resp.Body.Close()
		res.Status = Warn
		res.Message = fmt.Sprintf("The app answered with an error (%d). Check its logs.", resp.StatusCode)
	default:
		resp.Body.Close()
		res.Status = OK
		res.Message = fmt.Sprintf("Answering on port %d (HTTP %d).", port, resp.StatusCode)
	}
	return timed(res, start)
}

// HTTPS fetches the site the way a visitor would.
func (c *Checker) HTTPS(ctx context.Context, domain string) Check {
	start := time.Now()
	res := Check{ID: "https:" + domain, Label: "https://" + domain}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+domain+"/", nil)
	resp, err := c.HTTP.Do(req)
	switch {
	case err != nil && isTLS(err):
		res.Status = Warn
		res.Message = "The HTTPS certificate isn't ready yet. Caddy gets one automatically once DNS points here and ports 80 and 443 are open (see Ports)."
	case err != nil && (isRefused(err) || isTimeout(err)):
		res.Status = Fail
		res.Message = "Couldn't connect. Check that Caddy is running and ports 80 and 443 are open (see Ports)."
	case err != nil:
		res.Status = Fail
		res.Message = "Couldn't reach the site: " + err.Error()
	case resp.StatusCode == 502 || resp.StatusCode == 503 || resp.StatusCode == 504:
		resp.Body.Close()
		res.Status = Fail
		res.Message = fmt.Sprintf("Caddy is up but can't reach the app (HTTP %d). Start the app, or check the port in the site settings.", resp.StatusCode)
	case resp.StatusCode == 404:
		resp.Body.Close()
		res.Status = Warn
		res.Message = "The site answers, but with 404 Not Found. For a static site the built files may be missing: deploy it first."
	case resp.StatusCode >= 500:
		resp.Body.Close()
		res.Status = Warn
		res.Message = fmt.Sprintf("The site answered with an error (HTTP %d). Check the app's logs.", resp.StatusCode)
	case resp.StatusCode >= 400:
		resp.Body.Close()
		res.Status = Warn
		res.Message = fmt.Sprintf("The site answers, with HTTP %d.", resp.StatusCode)
	default:
		resp.Body.Close()
		res.Status = OK
		res.Message = fmt.Sprintf("Live (HTTP %d).", resp.StatusCode)
	}
	return timed(res, start)
}

// ---- files and services ----

// StaticDir checks that a built site exists at root.
func StaticDir(root string) Check {
	res := Check{ID: "static", Label: "Built files"}
	fi, err := os.Stat(filepath.Join(root, "index.html"))
	switch {
	case err == nil && !fi.IsDir():
		res.Status = OK
		res.Message = "Found index.html in " + root + "."
	case dirExists(root):
		res.Status = Fail
		res.Message = root + " exists but has no index.html. Check the build command and the folder name."
	default:
		res.Status = Fail
		res.Message = root + " doesn't exist yet. Deploy the app so it builds."
	}
	return res
}

func dirExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

// Service turns a systemd state into a check.
func Service(state, subState string) Check {
	res := Check{ID: "service", Label: "Service"}
	switch state {
	case "active":
		res.Status = OK
		res.Message = "Running (" + subState + ")."
	case "not-installed":
		res.Status = Fail
		res.Message = "There's no systemd service for this app yet. Use \"Write & start systemd service\"."
	case "failed":
		res.Status = Fail
		res.Message = "The service crashed. The logs below show why."
	case "unknown":
		res.Status = Skip
		res.Message = "systemd isn't available here, so the service state can't be read."
	default:
		res.Status = Fail
		res.Message = "The service isn't running (" + state + ")."
	}
	return res
}
