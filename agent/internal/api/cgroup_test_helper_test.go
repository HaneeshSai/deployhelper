package api

import "deployhelper/agent/internal/sitescan"

// sitescanReadCgroup makes every listener look like it runs under billingbackend.service,
// and returns the function that puts the real reader back.
func sitescanReadCgroup() func() {
	old := sitescan.ReadCgroup
	sitescan.ReadCgroup = func(int) string { return "0::/system.slice/billingbackend.service\n" }
	return func() { sitescan.ReadCgroup = old }
}
