package vault

import "strings"

// splitPage separates the query and the fragment from the rest of an address.
func splitPage(rawURL string) (page, rest string) {
	if i := strings.IndexAny(rawURL, "?#"); i >= 0 {
		return rawURL[:i], rawURL[i:]
	}
	return rawURL, ""
}

// pageKey is equal for two addresses of one page. It ignores a final slash in the path and the case of
// the host. Everything else can name another page, so it stays. The saved address never changes.
func pageKey(rawURL string) string {
	page, rest := splitPage(rawURL)
	if start := strings.Index(page, "://"); start >= 0 {
		host := start + len("://")
		if end := strings.IndexByte(page[host:], '/'); end >= 0 {
			host += end
		} else {
			host = len(page)
		}
		if !strings.Contains(page[:host], "@") { // a user name keeps its case
			page = strings.ToLower(page[:host]) + page[host:]
		}
	}
	return strings.TrimSuffix(page, "/") + rest
}

// PageAddresses returns the addresses that a browser can show for the page of a saved address.
func PageAddresses(rawURL string) []string {
	page, rest := splitPage(pageKey(rawURL))
	if strings.HasSuffix(page, "/") {
		return []string{page + "/" + rest} // the path ends in more than one slash
	}
	return []string{page + rest, page + "/" + rest}
}
