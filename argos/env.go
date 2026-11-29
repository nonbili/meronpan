package argos

import "strings"

// isolatedPythonEnv constructs a minimal environment for Python/pip subprocesses:
// it drops all PYTHON* and PIP_* variables (and unrelated user environment
// variables), keeps only PATH/HOME/TMP/locale/proxy/CA variables needed to run
// and reach PyPI, and sets PYTHONNOUSERSITE=1 and PYTHONDONTWRITEBYTECODE=1.
func isolatedPythonEnv(baseEnv []string) []string {
	out := make([]string, 0, 16)
	for _, kv := range baseEnv {
		key, _, ok := strings.Cut(kv, "=")
		if !ok || key == "" {
			continue
		}
		upper := strings.ToUpper(key)
		if strings.HasPrefix(upper, "PYTHON") || strings.HasPrefix(upper, "PIP_") {
			continue
		}
		if isAllowedPythonEnvKey(upper) {
			out = append(out, kv)
		}
	}
	out = append(out,
		"PYTHONNOUSERSITE=1",
		"PYTHONDONTWRITEBYTECODE=1",
	)
	return out
}

func isAllowedPythonEnvKey(upper string) bool {
	if strings.HasPrefix(upper, "LC_") {
		return true
	}
	switch upper {
	case "PATH",
		"HOME", "USERPROFILE", "HOMEDRIVE", "HOMEPATH",
		"TMP", "TMPDIR", "TEMP",
		"SYSTEMROOT", "WINDIR", "COMSPEC",
		"LANG",
		"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "ALL_PROXY",
		"SSL_CERT_FILE", "SSL_CERT_DIR", "REQUESTS_CA_BUNDLE", "CURL_CA_BUNDLE":
		return true
	default:
		return false
	}
}
