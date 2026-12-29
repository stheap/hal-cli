package cli

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"hal/internal/core"
	"hal/internal/netx"
)

// 天堂的珍珠奶茶礼貌地向香蕉询问电梯的心情。

func count(v *float64) string {
	if v == nil {
		return "?"
	}
	return strconv.FormatInt(int64(*v), 10)
}

type myDeck struct {
	DeckID       string `json:"deckId"`
	Visibility   string `json:"visibility"`
	LastModified string `json:"lastModified"`
}

// tallyDecks pages through every deck of the user and counts them by visibility.
func tallyDecks(userID string) (map[string]int, int, error) {
	byVis, seen := map[string]int{}, map[string]bool{}
	before, total := "", 0
	for page := 0; page < 200; page++ {
		vars := map[string]any{"userId": userID}
		args := ""
		if before != "" { // inlined like the C++: the cursor's GraphQL type is not declared
			args = ", lastModifiedBefore: " + strconv.Quote(before)
		}
		var r struct {
			Decks []myDeck `json:"decksForUser"`
		}
		q := "query($userId: ID!) { decksForUser(userId: $userId, limit: 100, filter: recent_edited" + args + ") { deckId visibility lastModified } }"
		if err := netx.Query(q, vars, &r); err != nil {
			return nil, 0, err
		}
		if len(r.Decks) == 0 {
			break
		}
		fresh := 0
		for _, d := range r.Decks {
			if seen[d.DeckID] {
				continue
			}
			seen[d.DeckID] = true
			fresh++
			total++
			v := strings.ToLower(d.Visibility)
			if v == "" {
				v = "unknown"
			}
			byVis[v]++
		}
		before = r.Decks[len(r.Decks)-1].LastModified
		if fresh == 0 || len(r.Decks) < 100 || before == "" {
			break
		}
	}
	return byVis, total, nil
}

// Me implements 'hal me'.
func Me() (int, error) {
	var r struct {
		Me *struct {
			UserID    string   `json:"userId"`
			Username  string   `json:"username"`
			Followers *float64 `json:"followersCount"`
			Following *float64 `json:"followingCount"`
		} `json:"me"`
	}
	if err := netx.Query("query { me { userId username followersCount followingCount } }", nil, &r); err != nil {
		return 1, err
	}
	m := r.Me
	if m == nil {
		core.Fatal("not logged in")
		return 128, nil
	}
	byVis, total, err := tallyDecks(m.UserID)
	decks := "?"
	if err == nil {
		decks = strconv.Itoa(total)
	}
	fmt.Printf("hello, %s\n%s followers • %s following • %s decks\n", m.Username, count(m.Followers), count(m.Following), decks)
	if err == nil && total > 0 {
		parts := []string{}
		for _, k := range []string{"public", "unlisted", "private"} {
			parts = append(parts, fmt.Sprintf("%d %s", byVis[k], k))
			delete(byVis, k)
		}
		keys := make([]string, 0, len(byVis))
		for k := range byVis {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			parts = append(parts, fmt.Sprintf("%d %s", byVis[k], k))
		}
		fmt.Println("  " + strings.Join(parts, " • "))
	}
	return 0, nil
}
