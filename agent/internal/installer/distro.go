package installer

import (
	"bufio"
	"os"
	"strings"
)

// Distro is a Linux distribution family the installer knows how to drive.
// Only systemd-based distros are supported since app services rely on it.
type Distro struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	PkgManager string `json:"pkgManager"` // apt | dnf | pacman
	Firewall   string `json:"firewall"`   // ufw | firewalld
}

var Distros = []Distro{
	{ID: "ubuntu", Name: "Ubuntu", PkgManager: "apt", Firewall: "ufw"},
	{ID: "debian", Name: "Debian", PkgManager: "apt", Firewall: "ufw"},
	{ID: "fedora", Name: "Fedora", PkgManager: "dnf", Firewall: "firewalld"},
	{ID: "rhel", Name: "RHEL / Rocky / AlmaLinux / CentOS Stream", PkgManager: "dnf", Firewall: "firewalld"},
	{ID: "arch", Name: "Arch Linux", PkgManager: "pacman", Firewall: "ufw"},
}

func Lookup(id string) (Distro, bool) {
	for _, d := range Distros {
		if d.ID == id {
			return d, true
		}
	}
	return Distro{}, false
}

// Detect guesses the distro from /etc/os-release. It is only a suggestion
// shown as the default in the UI; the user still confirms it.
func Detect() string {
	f, err := os.Open("/etc/os-release")
	if err != nil {
		return ""
	}
	defer f.Close()

	var id string
	var like []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), "=")
		if !ok {
			continue
		}
		v = strings.Trim(v, `"'`)
		switch k {
		case "ID":
			id = v
		case "ID_LIKE":
			like = strings.Fields(v)
		}
	}

	if _, ok := Lookup(id); ok {
		return id
	}
	for _, l := range append([]string{id}, like...) {
		switch l {
		case "debian":
			return "debian"
		case "rhel", "fedora", "centos":
			return "rhel"
		case "arch":
			return "arch"
		}
	}
	return ""
}
