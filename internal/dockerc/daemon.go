package dockerc

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"
)

// ClientAPIVersion is the Docker API version this client speaks, without the
// leading "v" that the request path carries.
const ClientAPIVersion = "1.41"

// Compatibility verdicts. They are fixed words, never free text.
const (
	CompatOK        = "ok"
	CompatEngineOld = "engine_old"
	CompatClientOld = "client_old"
	CompatUnknown   = "unknown"
)

const (
	maxDaemonText = 128
	maxRuntimes   = 20
)

// Daemon is the read-only daemon summary from /info and /version. Every
// string is plain text or "". It never carries the engine's name, data root,
// registry settings, proxies, labels, swarm details, plugins or init binary.
type Daemon struct {
	StorageDriver   string
	LoggingDriver   string
	CgroupDriver    string
	CgroupVersion   string
	KernelVersion   string
	OperatingSystem string
	Runtimes        []string // sorted, deduplicated, at most 20; never nil
	DefaultRuntime  string
	Rootless        bool
	LiveRestore     bool
	MinAPIVersion   string
}

// daemonText is plainText that also drops U+FFFD: encoding/json turns invalid
// UTF-8 into it, so it is how invalid bytes from the engine show up here.
func daemonText(s string, max int) string {
	if strings.ContainsRune(s, '\uFFFD') {
		return ""
	}
	return plainText(s, max)
}

// daemonFromWire builds a Daemon from the raw fields, sanitising each one.
func daemonFromWire(storage, logging, cgDriver, cgVersion, kernel, osName string, runtimes map[string]json.RawMessage, defRuntime string, secOpts []string, liveRestore bool, minAPI string) Daemon {
	d := Daemon{
		StorageDriver:   daemonText(storage, maxDaemonText),
		LoggingDriver:   daemonText(logging, maxDaemonText),
		CgroupDriver:    daemonText(cgDriver, maxDaemonText),
		CgroupVersion:   daemonText(cgVersion, maxDaemonText),
		KernelVersion:   daemonText(kernel, maxDaemonText),
		OperatingSystem: daemonText(osName, maxDaemonText),
		DefaultRuntime:  daemonText(defRuntime, maxDaemonText),
		LiveRestore:     liveRestore,
		MinAPIVersion:   daemonText(minAPI, maxDaemonText),
		Runtimes:        []string{},
	}
	seen := map[string]bool{}
	for name := range runtimes {
		if t := plainToken(name); t != "" && !seen[t] {
			seen[t] = true
			d.Runtimes = append(d.Runtimes, t)
		}
	}
	sort.Strings(d.Runtimes)
	if len(d.Runtimes) > maxRuntimes {
		d.Runtimes = d.Runtimes[:maxRuntimes]
	}
	for _, o := range secOpts {
		for _, part := range strings.Split(o, ",") {
			if part == "name=rootless" {
				d.Rootless = true
			}
		}
	}
	return d
}

// parseMajorMinor reads "major.minor" made of plain digits only.
func parseMajorMinor(s string) (major, minor int, ok bool) {
	a, b, found := strings.Cut(s, ".")
	if !found || a == "" || b == "" || len(a) > 6 || len(b) > 6 {
		return 0, 0, false
	}
	for _, p := range []string{a, b} {
		for i := 0; i < len(p); i++ {
			if p[i] < '0' || p[i] > '9' {
				return 0, 0, false
			}
		}
	}
	major, _ = strconv.Atoi(a)
	minor, _ = strconv.Atoi(b)
	return major, minor, true
}

func versionLess(a1, a2, b1, b2 int) bool {
	return a1 < b1 || (a1 == b1 && a2 < b2)
}

// CompatibilityStatus compares the engine's highest API version and its
// minimum supported API version with ClientAPIVersion, numerically on
// major.minor. engine_old: the engine tops out below the client. client_old:
// the engine's minimum is above the client. unknown: a reported version
// cannot be parsed. An engine that reports no minimum is not guessed about.
func CompatibilityStatus(engineAPI, minAPI string) string {
	cMaj, cMin, _ := parseMajorMinor(ClientAPIVersion)
	eMaj, eMin, ok := parseMajorMinor(engineAPI)
	if !ok {
		return CompatUnknown
	}
	if versionLess(eMaj, eMin, cMaj, cMin) {
		return CompatEngineOld
	}
	if minAPI == "" {
		return CompatOK
	}
	mMaj, mMin, ok := parseMajorMinor(minAPI)
	if !ok {
		return CompatUnknown
	}
	if versionLess(cMaj, cMin, mMaj, mMin) {
		return CompatClientOld
	}
	return CompatOK
}
