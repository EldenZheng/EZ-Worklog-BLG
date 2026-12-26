package backend

import (
	"encoding/json"
	"os"
	"strings"
)

// Everything the app does on GitHub goes through gh, as whichever of its
// signed-in accounts is active. Settings' GitHub username only says whose
// commits to list, and its Worklog owner whose worklogs to count.

const gitHubHost = "github.com"

// GitHubAccounts lists the accounts gh is signed in to, and the active one.
func GitHubAccounts() (logins []string, active string, err error) {
	out, err := Gh([]string{"auth", "status", "--hostname", gitHubHost, "--json", "hosts"})
	if err != nil {
		return nil, "", err
	}
	var got struct {
		Hosts map[string][]struct {
			Login  string `json:"login"`
			Active bool   `json:"active"`
		} `json:"hosts"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		return nil, "", GhErr("Could not read gh's accounts: %v", err)
	}
	for _, a := range got.Hosts[gitHubHost] {
		if a.Login == "" {
			continue
		}
		logins = append(logins, a.Login)
		if a.Active {
			active = a.Login
		}
	}
	return logins, active, nil
}

// ActiveGitHubAccount is the account gh is on. It asks gh's own settings rather
// than GitHub, so it is quick enough to run each time the app comes to the
// front: gh in a terminal may have switched it.
func ActiveGitHubAccount() (string, error) {
	if os.Getenv("GH_TOKEN") != "" || os.Getenv("GITHUB_TOKEN") != "" {
		return GhCurrentUser() // gh goes by the token, whichever account is active
	}
	out, err := Gh([]string{"config", "get", "user", "--host", gitHubHost})
	return strings.TrimSpace(out), err
}

// SwitchGitHubAccount makes login gh's active account, for the app and for gh
// everywhere else on this computer.
func SwitchGitHubAccount(login string) error {
	_, err := Gh([]string{"auth", "switch", "--hostname", gitHubHost, "--user", login})
	return err
}
