package fluxer

import (
	"iter"
	"net/url"
	"strconv"
)

// paginate iterates over a listing that is read page by page. fetch gets the cursor of the
// last item, start for the first page. Iteration ends after a page shorter than size, after an
// item without cursor or after yielding the first error.
func paginate[T any](size int, start string, cursor func(T) string, fetch func(cursor string, limit int) ([]T, error)) iter.Seq2[T, error] {
	return func(yield func(T, error) bool) {
		for at := start; ; {
			page, err := fetch(at, size)
			if err != nil {
				var zero T
				yield(zero, err)
				return
			}
			for _, item := range page {
				if !yield(item, nil) {
					return
				}
			}
			if len(page) < size {
				return
			}
			if at = cursor(page[len(page)-1]); at == "" {
				return
			}
		}
	}
}

func userID(u User) string { return u.ID }

func withQuery(path string, v url.Values) string {
	if len(v) == 0 {
		return path
	}
	return path + "?" + v.Encode()
}

func afterQuery(after string, limit int) string {
	v := url.Values{}
	if after != "" {
		v.Set("after", after)
	}
	if limit > 0 {
		v.Set("limit", strconv.Itoa(limit))
	}
	return withQuery("", v)
}
