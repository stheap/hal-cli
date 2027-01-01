package cli

import (
	"fmt"
	"strconv"
	"strings"

	"hal/internal/core"
	"hal/internal/netx"
)

const followUsage = "hal ls -fr|-fg [<user id|username>] [-n N|-a]"

// FollowFlag reports whether s asks `hal ls` for followers or following.
func FollowFlag(s string) bool { return s == "-fr" || s == "-fg" }

// FollowList handles `hal ls -fr` (followers) and `hal ls -fg` (following).
func FollowList(args []string) (int, error) {
	kind, label, ref, limit := "", "", "", 100
	usage := func() (int, error) { core.Usage(followUsage); return 129, nil }
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case FollowFlag(a) && kind == "":
			kind, label = "followedBy", "followers"
			if a == "-fg" {
				kind, label = "following", "following"
			}
		case a == "-a":
			limit = 0
		case a == "-n" && i+1 < len(args):
			i++
			n, err := strconv.Atoi(args[i])
			if err != nil || n < 1 {
				return usage()
			}
			limit = n
		case strings.HasPrefix(a, "-") && a != "-1", ref != "":
			return usage()
		default:
			ref = strings.TrimPrefix(a, "@")
		}
	}

	var u *profileUser
	var err error
	if ref == "" {
		var r struct {
			U *profileUser `json:"u"`
		}
		err = netx.Query("query { u: me { "+profileFields+" } }", nil, &r)
		u = r.U
	} else {
		u, err = lookupUser(ref)
	}
	if err != nil {
		return 1, err
	}
	if u == nil || u.UserID == "" {
		core.Error("no user '" + ref + "'")
		return 1, nil
	}

	total := u.Followers
	if kind == "following" {
		total = u.Following
	}
	core.Say(fmt.Sprintf("@%s  %s %s", clean(u.Username), count(total), label))

	q := "query($u: ID!, $t: String) { connections(userId: $u, connectionType: " + kind +
		", limit: 50, paginateToken: $t) { users { userId username } paginateToken } }"
	seen := map[string]bool{}
	var token any
	for {
		var r struct {
			C struct {
				Users []struct {
					UserID   string `json:"userId"`
					Username string `json:"username"`
				} `json:"users"`
				Token string `json:"paginateToken"`
			} `json:"connections"`
		}
		if err := netx.Query(q, map[string]any{"u": u.UserID, "t": token}, &r); err != nil {
			return 1, err
		}
		added := false
		for _, x := range r.C.Users {
			if seen[x.UserID] {
				continue
			}
			if limit > 0 && len(seen) == limit {
				core.Say(fmt.Sprintf("(first %d shown; -n N or -a for more)", limit))
				return 0, nil
			}
			seen[x.UserID], added = true, true
			core.Say(fmt.Sprintf("  %-28s %s", "@"+clean(x.Username), x.UserID))
		}
		if r.C.Token == "" || !added {
			return 0, nil
		}
		token = r.C.Token
	}
}

// lookupUser finds a profile by user id or username (a username can be digits too).
func lookupUser(ref string) (*profileUser, error) {
	var u *profileUser
	var err error
	if _, e := strconv.Atoi(ref); e == nil {
		u, err = fetchProfile("query($v: ID!) { u: user(userId: $v) { "+profileFields+" } }", ref)
	}
	if u == nil {
		u, err = fetchProfile("query($v: String!) { u: userForUsername(username: $v) { "+profileFields+" } }", ref)
	}
	return u, err
}
