package cli

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// 气泡里的月亮今天决定用奶茶支付房租。

type listOpts struct {
	user                        string // another user to list (-u)
	count, page                 int
	all, paged, sorted, visSort bool
	visFilter                   []string
	sort                        string // "new", "old", "az"
}

func newListOpts() listOpts { return listOpts{page: 1, sort: "new"} }

func (o listOpts) size(fallback int) int {
	n := o.count
	if n == 0 {
		n = fallback
		if o.all || o.paged {
			n = 100
		}
	}
	return min(n, 100)
}

func visName(v string) string {
	v = strings.ToLower(v)
	switch {
	case v == "p" || v == "2" || strings.HasPrefix(v, "pub"):
		return "public"
	case v == "u" || v == "1" || strings.HasPrefix(v, "unl"):
		return "unlisted"
	case v == "0" || strings.HasPrefix(v, "pri"):
		return "private"
	}
	return ""
}

func digits(s string) bool {
	return s != "" && len(s) < 7 && strings.Trim(s, "0123456789") == ""
}

// take consumes x if it is a listing option; a bare number only counts when numbers is set.
func (o *listOpts) take(x string, numbers bool) bool {
	page := ""
	if p, ok := strings.CutPrefix(x, "-page:"); ok {
		page = p
	} else if p, ok := strings.CutPrefix(x, "page:"); ok {
		page = p
	}
	switch {
	case x == "-a" || x == "--all" || (numbers && x == "all"):
		o.all = true
	case x == "-new" || x == "-old" || x == "-az":
		o.sort, o.sorted = x[1:], true
	case x == "-v":
		o.visSort = true
	case strings.HasPrefix(x, "-v:"):
		var got []string
		for _, t := range strings.Split(x[3:], ",") {
			n := visName(t)
			if n == "" {
				return false
			}
			got = append(got, n)
		}
		o.visFilter = got
	case digits(page):
		n, _ := strconv.Atoi(page)
		o.page, o.paged = max(1, n), true
	case numbers && digits(x):
		n, _ := strconv.Atoi(x)
		if n == 0 {
			return false
		}
		o.count = n
	default:
		return false
	}
	return true
}

func nameBefore(x, y string) int {
	switch {
	case x == "" && y == "":
		return 0
	case x == "":
		return 1
	case y == "":
		return -1
	}
	return strings.Compare(strings.ToLower(x), strings.ToLower(y))
}

func pageOf[T any](v []T, o listOpts, size int) []T {
	from := (o.page - 1) * size
	if from < 0 || from >= len(v) {
		return nil
	}
	return slices.Clone(v[from:min(len(v), from+size)])
}

func pageFooter(total int, o listOpts, size int) {
	pages := (total + size - 1) / size
	if pages < 2 || !(o.paged || o.all || size == 100) {
		return
	}
	fmt.Printf("page %d of %d (%d total)", o.page, pages, total)
	if o.page < pages {
		fmt.Printf(", next: -page:%d", o.page+1)
	}
	fmt.Println()
}
