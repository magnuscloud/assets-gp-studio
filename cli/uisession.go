package cli

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/magnuscloud/assets-gp-studio/internal/brand"
	"github.com/magnuscloud/assets-gp-studio/server"
)

// ReconnectWait is how long a new UI run waits for an already open tab to
// find it before opening a new one. Open tabs retry about once a second.
const ReconnectWait = 3 * time.Second

// The session file keeps each port's current UI token in the user's cache
// folder, readable by this user only. A new run on the same port uses it to
// let the open tab carry on (server.AcceptPrevious) and to stop an older run
// still holding the port (POST /api/quit).
func sessionFile() (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(cache, brand.Command, "ui-session.json"), nil
}

func readSessions() map[string]string {
	m := map[string]string{}
	f, err := sessionFile()
	if err != nil {
		return m
	}
	b, err := os.ReadFile(f)
	if err != nil {
		return m
	}
	_ = json.Unmarshal(b, &m)
	return m
}

// PreviousToken returns the token of the last UI run on port, or "".
func PreviousToken(port int) string { return readSessions()[strconv.Itoa(port)] }

// SaveSession records srv's token for its port. Errors are ignored: without
// the file, a restart simply opens a new tab as before.
func SaveSession(port int, token string) {
	f, err := sessionFile()
	if err != nil {
		return
	}
	m := readSessions()
	m[strconv.Itoa(port)] = token
	b, _ := json.Marshal(m)
	if os.MkdirAll(filepath.Dir(f), 0o700) != nil {
		return
	}
	tmp := f + ".tmp"
	if os.WriteFile(tmp, b, 0o600) != nil {
		return
	}
	if os.Rename(tmp, f) != nil {
		os.Remove(tmp)
	}
}

// StartSession makes srv, now listening on port, take over from the last run
// on that port: the open tab may trade the old token for the new one.
func StartSession(srv *server.Server, port int) {
	srv.AcceptPrevious(PreviousToken(port))
	SaveSession(port, srv.Token())
}

// askQuit asks an older GP Studio UI on port to stop, using its token from
// the session file. It reports whether one agreed.
func askQuit(port int) bool {
	tok := PreviousToken(port)
	if tok == "" {
		return false
	}
	host := "127.0.0.1:" + strconv.Itoa(port)
	req, err := http.NewRequest(http.MethodPost, "http://"+host+"/api/quit", strings.NewReader("{}"))
	if err != nil {
		return false
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(server.TokenHeader, tok)
	c := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{Proxy: nil}}
	res, err := c.Do(req)
	if err != nil {
		return false
	}
	res.Body.Close()
	return res.StatusCode == http.StatusOK
}
