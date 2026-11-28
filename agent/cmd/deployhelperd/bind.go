package main

import (
	"fmt"
	"net"
	"strings"
)

// chooseAddr decides where the panel listens. With the login off, anyone who
// can reach the port gets a root shell, so it must stay on this machine unless
// the operator explicitly asked otherwise.
func chooseAddr(env string, authDisabled, allowPublic bool) (string, error) {
	addr := env
	if addr == "" {
		if authDisabled && !allowPublic {
			return "127.0.0.1:8099", nil
		}
		return ":8099", nil
	}
	if !authDisabled || allowPublic {
		return addr, nil
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return "", fmt.Errorf("DEPLOYHELPER_ADDR %q isn't host:port", addr)
	}
	if strings.EqualFold(host, "localhost") {
		return addr, nil
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return addr, nil
	}
	return "", fmt.Errorf("the login is turned off, so the panel must listen on a loopback address (for example 127.0.0.1:8099), not %q. "+
		"Reach it through an SSH tunnel, or set DEPLOYHELPER_ALLOW_PUBLIC_NOAUTH=1 if you really mean to expose an unauthenticated root console", addr)
}
