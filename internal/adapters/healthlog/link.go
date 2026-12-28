package healthlog

import (
	"errors"
	"net/url"
	"strings"
)

// PairingLink returns the link that opens the app with the address and the code filled in.
// It refuses the addresses that the app refuses.
func PairingLink(server, code string) (string, error) {
	if !strings.Contains(server, "://") {
		server = "https://" + server
	}
	u, err := url.Parse(server)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("the server address must look like https://name.example.org, the app refuses anything else")
	}
	q := url.Values{"server": {strings.TrimRight(server, "/")}, "code": {code}}
	return "healthlog-sync://pair?" + q.Encode(), nil
}
