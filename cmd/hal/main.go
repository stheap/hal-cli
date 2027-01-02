// Command hal works on Castle decks from the terminal.
package main

import (
	"fmt"
	"os"
	"slices"
	"strings"

	"hal/internal/cli"
	"hal/internal/core"
	"hal/internal/editor"
	"hal/internal/netx"
)

// 云朵奶茶香蕉今天在天堂的气泡里办理登机手续。

const version = "0.9.0"

const help = `Hal ` + version + `

usage: hal <command> [<args>]

record your work on the current deck
   status                        uncommitted changes and unpushed commits
   grep [-a] <text>              search rules, text, tags and variables (-a = every local deck)
   diff                          show what changed since the last commit
   commit -m <msg>               record your local edits
   log [n|all]                   show commits of the current deck
   revert <hash> [dry] [-y]      restore the deck to an earlier commit
   audio [status|pull|upload|on|off|global on|off|default]

account
   login | logout | whoami
   deploy [<deck>]               local card editor (also: serve)
   goldfish                      Goldfish, Hal's client wrapper (WIP)
   goldfish comment <party|deck> <image> [msg]  post an image
   ls -s | rm -s <n>|-a          list or stop deploy sessions
   ls -d -u <user>               another user's decks (public ones)
   ls -b [<deck>]                your boosted decks, or who boosted a deck
   ls -fr | -fg [<user>]         followers / following (yours by default) [-n N|-a]
   ls -l                         loaders you can use, ranked by ID (* = current)
   loader [<ID>]                 show the loader Play uses, or switch to another
   loader update [<ID>]          fetch the newest version of the loaders
   util <thing>                  Castle's own API operations for testing: home, react, party, ...
   docs [topic]                  Castle's docs offline [-l list] [-s search]
   me                            hello, <user> + followers / following / decks counts
   profile <user id|username>    a user's id, status, follower counts, Dweller and bio
   backup <deck>                 dated copy of one deck in ~/hal-backups (also: archive)
   restore <deck> [-y]           put a backup into your local copy (then push)
`

var commands = []string{"cd", "work", "ok", "clone", "new", "deck", "list", "ls", "find", "id", "config", "rm", "fp", "status", "grep", "diff",
	"docs", "util", "sweep", "commit", "push", "log", "revert", "deploy", "audio", "login", "logout", "whoami", "me", "serve", "goldfish", "loader", "profile", "backup", "archive", "restore",
	"publish", "unlist", "priv", "help"}

// commands that work without a token
var local = map[string]bool{"login": true, "logout": true, "work": true, "start": true, "status": true, "grep": true,
	"help": true, "-h": true, "--help": true, "version": true, "-v": true, "--version": true, "cd": true, "id": true, "restore": true, "docs": true, "doc": true}

func notACommand(cmd string) int {
	core.Info("hal: '" + cmd + "' is not a hal command. See 'hal --help'.")
	core.PrintSimilar(core.SimilarTo(cmd, commands), "command")
	return 1
}

func sessionFlag(s string) bool { return s == "-s" || s == "--session" }

func loaderFlag(s string) bool { return s == "-l" || s == "-loader" || s == "--loader" }

func run(a []string) (int, error) {
	if len(a) == 0 {
		fmt.Print(help)
		return 0, nil
	}
	cmd, rest := strings.ToLower(a[0]), a[1:]
	flag := func(short, long string) bool { return len(rest) > 0 && (rest[0] == short || rest[0] == long) }
	if cmd == "docs" || cmd == "doc" { // local only
		return cli.Docs(rest)
	}
	if cmd == "util" { // needs login, never touches a deck
		return cli.Util(rest)
	}
	switch {
	case cmd == "goldfish":
		if len(rest) > 0 && rest[0] == "comment" {
			return cli.GoldfishComment(rest[1:])
		}
		if len(rest) > 0 {
			core.Usage("hal goldfish")
			return 129, nil
		}
		return editor.Goldfish()
	case cmd == "deploy" || cmd == "serve": // without a name it is local only
		if len(rest) > 0 && strings.HasPrefix(rest[0], "-") {
			core.Usage("hal deploy [<nick|title>]")
			return 129, nil
		}
		if q := strings.TrimSpace(strings.Join(rest, " ")); q != "" {
			dir := cli.OpenDeck(q)
			if dir == "" {
				return 1, nil
			}
			if err := os.Chdir(dir); err != nil {
				return 128, err
			}
		}
		return editor.Deploy()
	case cmd == "loader":
		return cli.Loader(rest)
	case (cmd == "list" || cmd == "ls") && slices.ContainsFunc(rest, cli.BoostFlag):
		if core.Token() == "" {
			if err := netx.Login(); err != nil {
				return 1, err
			}
		}
		return cli.BoostList(rest)
	case (cmd == "list" || cmd == "ls") && slices.ContainsFunc(rest, cli.FollowFlag):
		if core.Token() == "" {
			if err := netx.Login(); err != nil {
				return 1, err
			}
		}
		return cli.FollowList(rest)
	case (cmd == "list" || cmd == "ls") && slices.ContainsFunc(rest, loaderFlag):
		return cli.LoaderList()
	case (cmd == "list" || cmd == "ls") && slices.ContainsFunc(rest, sessionFlag):
		return cli.ListSessions()
	case (cmd == "rm" || cmd == "delete") && slices.ContainsFunc(rest, sessionFlag):
		return cli.StopSessions(slices.DeleteFunc(slices.Clone(rest), sessionFlag))
	}
	// first run: log in, then carry on (but report a mistyped command first)
	if !local[cmd] && core.Token() == "" {
		if len(core.SimilarTo(cmd, commands)) > 0 && !slices.Contains(commands, cmd) {
			return notACommand(cmd), nil
		}
		if err := netx.Login(); err != nil {
			return 1, err
		}
	}
	newCard := func(args []string) (int, error) {
		nick, title := "", ""
		for i := 0; i < len(args); i++ {
			if args[i] == "-t" || args[i] == "--title" {
				if i+1 < len(args) {
					i++
					title = args[i]
				}
			} else if nick == "" {
				nick = args[i]
			}
		}
		return cli.CardNew(nick, title)
	}
	switch cmd {
	case "work", "start":
		return cli.Work(strings.Join(rest, " "))
	case "list", "ls", "find":
		return cli.List(cmd, rest)
	case "push":
		return cli.Push(rest)
	case "cd":
		return cli.Cd(strings.Join(rest, " "))
	case "id":
		return cli.ID(strings.Join(rest, " "))
	case "ok", "init":
		ref, force := "", false
		for _, x := range rest {
			switch l := strings.ToLower(x); {
			case l == "force" || l == "-f" || l == "--force":
				force = true
			case cli.AudioFlag(x):
			case ref == "":
				ref = x
			}
		}
		return cli.Init(ref, force)
	case "repair":
		return cli.Repair(strings.Join(rest, " "))
	case "clone", "remix":
		return cli.Remix(rest)
	case "config":
		return cli.Config(rest)
	case "publish", "unlist", "priv":
		return cli.Vis(cmd, rest)
	case "private":
		return cli.Vis("priv", rest)
	case "deck":
		if flag("-n", "--new") {
			return cli.DeckNew(strings.Join(rest[1:], " "))
		}
		core.Usage("hal deck -n [<title>]")
		return 129, nil
	case "new":
		if flag("-d", "--deck") {
			return cli.DeckNew(strings.Join(rest[1:], " "))
		}
		if flag("-c", "--card") {
			return newCard(rest[1:])
		}
		core.Usage("hal new -d [<title>]\n   or: hal new -c [<nickname>] [-t <title>]")
		return 129, nil
	case "card":
		if flag("-n", "--new") {
			return newCard(rest[1:])
		}
		if flag("-r", "--rename") {
			return cli.CardRename("rename card " + strings.Join(rest[1:], " "))
		}
		core.Usage("hal card -n [<nickname>] [-t <title>]\n   or: hal card -r [<card>] <title>")
		return 129, nil
	case "rm", "delete":
		yes, force, ref := false, false, ""
		for i := 1; i < len(rest); i++ {
			switch strings.ToLower(rest[i]) {
			case "-y", "--yes":
				yes = true
			case "-f", "--force":
				force = true
			default:
				if ref == "" {
					ref = rest[i]
				}
			}
		}
		if flag("-d", "--deck") {
			return cli.DeleteDeck(ref, yes)
		}
		if flag("-c", "--card") {
			return cli.CardDelete(ref, yes, force)
		}
		core.Usage("hal rm -d <deck> [-y]\n   or: hal rm -c [<card>] [-y] [-f]")
		return 129, nil
	case "help", "-h", "--help":
		fmt.Print(help)
	case "version", "-v", "--version":
		core.Say("Hal " + version)
	case "status":
		return cli.Status()
	case "diff":
		return cli.Diff()
	case "sweep":
		if len(rest) == 0 || !strings.EqualFold(rest[0], "cmt") {
			core.Usage("hal sweep cmt <keywords>[, <username>] <deck> [-y] [--dry-run]")
			return 129, nil
		}
		return cli.SweepComment(rest[1:])
	case "grep":
		return cli.Grep(rest)
	case "commit":
		return cli.Commit(rest)
	case "log", "history":
		return cli.Log(rest)
	case "revert":
		return cli.Revert(rest)
	case "fp":
		return cli.Fp(rest)
	case "schema":
		return cli.Schema(rest)
	case "cauldron":
		return cli.Cauldron(rest)
	case "restore":
		return cli.Restore(rest)
	case "backup", "archive":
		return cli.Backup(rest)
	case "profile":
		return cli.Profile(rest)
	case "me":
		return cli.Me()
	case "audio":
		return cli.Audio(rest)
	case "login":
		return 0, netx.Login()
	case "logout":
		if err := core.SetToken(""); err != nil {
			return 128, err
		}
		if err := core.SetConfigKey("username", ""); err != nil {
			return 128, err
		}
		core.Say("Logged out.")
	case "whoami":
		u, ok := netx.Me()
		if !ok {
			core.Fatal("not logged in")
			return 128, nil
		}
		core.Say(u)
	default:
		return notACommand(cmd), nil
	}
	return 0, nil
}

func main() {
	code, err := run(os.Args[1:])
	if err != nil {
		core.Fatal(err.Error())
		m := strings.ToLower(err.Error())
		for _, w := range []string{"auth", "token", "log in", "logged", "unauthor"} {
			if strings.Contains(m, w) {
				core.Hint("your login may have expired, try 'hal login'")
				break
			}
		}
		code = 128
	}
	os.Exit(code)
}
