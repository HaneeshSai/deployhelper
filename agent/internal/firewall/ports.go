// Package firewall shows what is listening on the server and manages simple
// port rules through ufw or firewalld.
package firewall

import (
	"context"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

type ListeningPort struct {
	Port      int      `json:"port"`
	Proto     string   `json:"proto"`
	Addresses []string `json:"addresses"`
	Exposure  string   `json:"exposure"` // public: reachable on every interface; local: this machine only
	Process   string   `json:"process"`
	PID       int      `json:"pid"`
}

var processRe = regexp.MustCompile(`users:\(\("([^"]+)",pid=(\d+)`)

func isLoopback(addr string) bool {
	return addr == "::1" || strings.HasPrefix(addr, "127.") || addr == "localhost"
}

// splitAddr splits "0.0.0.0:22", "[::]:22" or "*:22" into address and port.
func splitAddr(s string) (string, int, bool) {
	i := strings.LastIndex(s, ":")
	if i < 0 {
		return "", 0, false
	}
	port, err := strconv.Atoi(s[i+1:])
	if err != nil {
		return "", 0, false
	}
	addr := strings.Trim(s[:i], "[]")
	if addr == "*" || addr == "" {
		addr = "0.0.0.0"
	}
	// Scoped addresses look like "127.0.0.53%lo"; the scope doesn't matter here.
	addr, _, _ = strings.Cut(addr, "%")
	return addr, port, true
}

// ParseSS turns `ss -H -lntup` output into one entry per port and protocol,
// merging the IPv4 and IPv6 listeners of the same service.
func ParseSS(out string) []ListeningPort {
	byKey := map[string]*ListeningPort{}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 5 {
			continue
		}
		proto := f[0]
		if proto != "tcp" && proto != "udp" {
			continue
		}
		addr, port, ok := splitAddr(f[4])
		if !ok {
			continue
		}
		key := proto + ":" + strconv.Itoa(port)
		lp := byKey[key]
		if lp == nil {
			lp = &ListeningPort{Port: port, Proto: proto, Exposure: "local"}
			byKey[key] = lp
		}
		if !contains(lp.Addresses, addr) {
			lp.Addresses = append(lp.Addresses, addr)
		}
		if !isLoopback(addr) {
			lp.Exposure = "public"
		}
		if m := processRe.FindStringSubmatch(line); m != nil && lp.Process == "" {
			lp.Process = m[1]
			lp.PID, _ = strconv.Atoi(m[2])
		}
	}
	out2 := make([]ListeningPort, 0, len(byKey))
	for _, lp := range byKey {
		sort.Strings(lp.Addresses)
		out2 = append(out2, *lp)
	}
	sort.Slice(out2, func(i, j int) bool {
		if out2[i].Port != out2[j].Port {
			return out2[i].Port < out2[j].Port
		}
		return out2[i].Proto < out2[j].Proto
	})
	return out2
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// Listening runs ss. Process names are only available for the agent's own
// processes unless it runs as root, which is the case on a server.
func Listening(ctx context.Context) ([]ListeningPort, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ss", "-H", "-lntup").Output()
	if err != nil {
		return nil, err
	}
	return ParseSS(string(out)), nil
}
