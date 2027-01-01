package netx

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"time"

	"hal/internal/core"
	"hal/internal/loader"
)

// Me returns the username of the saved login, if it still works.
func Me() (string, bool) {
	var r struct {
		Me *struct {
			Username string `json:"username"`
		} `json:"me"`
	}
	if Query("query { me { userId username isAnonymous } }", nil, &r) != nil || r.Me == nil {
		return "", false
	}
	_ = core.SetConfigKey("username", r.Me.Username) // only a cache
	return r.Me.Username, true
}

func openURL(url string) {
	for _, c := range []string{"termux-open-url", "xdg-open", "open"} {
		if exec.Command(c, url).Run() == nil {
			return
		}
	}
}

// Login runs the browser login: opens a URL, then polls for up to 10 minutes.
func Login() error {
	if core.Token() != "" {
		if u, ok := Me(); ok {
			core.Say("Already logged in as " + u + ".")
			setupLoader()
			return nil
		}
		core.Warning("saved token expired, logging in again")
	}
	var start struct {
		S struct {
			PollToken string `json:"pollToken"`
			URL       string `json:"url"`
		} `json:"startCLILogin"`
	}
	if err := Query("mutation { startCLILogin { pollToken url } }", nil, &start); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "To authorize hal, open this URL:\n\n\t%s\n\n", start.S.URL)
	openURL(start.S.URL)

	for range 600 {
		time.Sleep(time.Second)
		var p struct {
			U *struct {
				Username string `json:"username"`
				Token    string `json:"token"`
			} `json:"pollForCLILogin"`
		}
		err := Query("query($pollToken: String!) { pollForCLILogin(pollToken: $pollToken)"+
			" { userId username token isAnonymous } }", map[string]any{"pollToken": start.S.PollToken}, &p)
		if err != nil || p.U == nil || p.U.Token == "" {
			continue // not ready yet
		}
		if err := core.SetToken(p.U.Token); err != nil {
			return err
		}
		_ = core.SetConfigKey("username", p.U.Username)
		core.Say("Logged in as " + p.U.Username + ".")
		setupLoader()
		return nil
	}
	return errors.New("Authentication failed: login timed out")
}

// setupLoader sets up the Hercules loader. The first time, it also says what the loader is.
func setupLoader() {
	first := !loader.Ready()
	if first {
		core.Say(loader.Intro)
	}
	if err := loader.Setup(os.Stdout); err != nil {
		core.Warning("loader setup failed: " + err.Error() + " (Play will try again)")
		return
	}
	if first {
		core.Say("Loader ready.")
	}
}
