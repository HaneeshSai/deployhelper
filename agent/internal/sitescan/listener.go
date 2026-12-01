package sitescan

import (
	"os"
	"strconv"
	"strings"

	"deployhelper/agent/internal/firewall"
)

// Listener is the program that answers on a local port, found from the sockets
// the server has open.
type Listener struct {
	Port     int    `json:"port"`
	Process  string `json:"process"` // the program's name, e.g. node, gunicorn
	PID      int    `json:"pid"`
	Unit     string `json:"unit"`     // the system service it runs under, e.g. myapi.service
	UserUnit string `json:"userUnit"` // a user-level service (systemctl --user), not on the system list
	Docker   bool   `json:"docker"`   // it is a container's published port
	Public   bool   `json:"public"`   // reachable from outside, not just from this machine
}

// ReadCgroup returns /proc/<pid>/cgroup. A variable so tests (here and in the API) can stand in for it.
var ReadCgroup = func(pid int) string {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cgroup")
	if err != nil {
		return ""
	}
	return string(b)
}

// ParseCgroup finds the systemd service a process belongs to. The control group
// path ends in the unit, for example 0::/system.slice/myapi.service. A docker-<id>.scope
// marks a container.
//
// A process that sits under a user's own manager (user@1000.service) was started
// by that user, not by the system: it is either a user-level service
// (userUnit, managed with `systemctl --user`) or something launched by hand in a
// session (no unit at all). Reporting user@1000.service for it would be wrong.
func ParseCgroup(text string) (unit, userUnit string, docker bool) {
	for _, line := range strings.Split(text, "\n") {
		parts := strings.SplitN(line, ":", 3)
		path := line
		if len(parts) == 3 {
			path = parts[2]
		}
		segs := strings.Split(path, "/")
		underUser := false
		for _, seg := range segs {
			if strings.HasPrefix(seg, "user@") && strings.HasSuffix(seg, ".service") {
				underUser = true
			}
		}
		for _, seg := range segs {
			switch {
			case strings.HasPrefix(seg, "user@") && strings.HasSuffix(seg, ".service"):
				// the user's manager itself, never the program's own service
			case strings.HasSuffix(seg, ".service") && seg != "":
				if underUser {
					userUnit = seg
				} else {
					unit = seg
				}
			case strings.HasPrefix(seg, "docker-") && strings.HasSuffix(seg, ".scope"), strings.HasPrefix(seg, "libpod-") && strings.HasSuffix(seg, ".scope"):
				docker = true
			}
		}
	}
	return unit, userUnit, docker
}

// ListenerFor says what listens on a local TCP port, given the server's open
// sockets (firewall.Listening).
func ListenerFor(listening []firewall.ListeningPort, port int) (Listener, bool) {
	for _, lp := range listening {
		if lp.Port != port || lp.Proto != "tcp" {
			continue
		}
		l := Listener{Port: port, Process: lp.Process, PID: lp.PID, Public: lp.Exposure == "public"}
		if lp.PID > 0 {
			l.Unit, l.UserUnit, l.Docker = ParseCgroup(ReadCgroup(lp.PID))
		}
		// docker-proxy publishes a container's port on the host.
		if lp.Process == "docker-proxy" {
			l.Docker = true
		}
		return l, true
	}
	return Listener{}, false
}
