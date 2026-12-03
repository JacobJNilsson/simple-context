package router

import (
	"cmp"
	"context"
	"math"
	"slices"
	"strings"
	"unicode"

	"github.com/JacobJNilsson/simple-context/internal/protocol"
)

// maxQueryTerms caps the terms of one query, so a query of 1 KiB of short words cannot make scoring slow.
const maxQueryTerms = 16

// mountReply is the search reply of the mount named mount.
type mountReply struct {
	mount string
	reply protocol.Reply
}

// search sends the search to each mount that in selects at the same time, and merges their hits into one ranked list.
// A mount that fails or misses the deadline becomes a branch error, and only an in that names no branch fails the search.
func (r *Router) search(ctx context.Context, req protocol.Request) protocol.Reply {
	var p protocol.SearchParams
	decodeParams(req, &p)
	if p.Limit == 0 {
		p.Limit = protocol.DefaultSearchLimit
	}
	in, _ := protocol.ParsePath(p.In)
	mounts, err := r.searchMounts(in)
	if err != nil {
		return protocol.Failure(req, err)
	}
	forwarded := protocol.SearchParams{Query: p.Query, Limit: p.Limit}
	if len(in) > 0 {
		forwarded.In = in[1:].String()
	}
	replies := make(chan mountReply, len(mounts))
	for name, mount := range mounts {
		go func() {
			replies <- mountReply{mount: name, reply: r.forward(ctx, req, mount, forwarded)}
		}()
	}
	// Handle sets a deadline on every ctx, and the router keeps the forwarding margin to send its own reply in time.
	deadline, _ := ctx.Deadline()
	wait, cancel := context.WithDeadline(ctx, deadline.Add(-protocol.ForwardingMargin))
	defer cancel()
	m := merge{terms: queryTerms(p.Query), limit: p.Limit, narrowed: len(in) > 0}
	if err := m.collect(wait, replies, mounts); err != nil {
		return protocol.Failure(req, err)
	}
	return protocol.Success(req, m.result())
}

// searchMounts returns the mounts that a search with the branch path in goes to, keyed by mount name.
// An empty in selects every mount, and an in whose first segment names no mount gives not_found.
func (r *Router) searchMounts(in protocol.Path) (map[string]protocol.Handler, *protocol.Error) {
	if len(in) == 0 {
		return r.mounts, nil
	}
	mount, err := r.mount(in)
	if err != nil {
		return nil, err
	}
	return map[string]protocol.Handler{in[0]: mount}, nil
}

// merge collects the hits and the branch errors of the mount replies to one search.
type merge struct {
	terms []string
	limit int
	// narrowed is true when the search has an in, so a not_found from the one selected mount means that in names no branch.
	narrowed bool
	hits     []protocol.Hit
	errors   []protocol.BranchError
	// truncated is true when a mount reply was truncated or the merge dropped hits to keep to limit.
	truncated bool
}

// collect adds each reply from replies until every mount in mounts answered or wait ends.
// Each mount that has not answered when wait ends gets a timeout entry. It returns the error that fails the whole search.
func (m *merge) collect(wait context.Context, replies <-chan mountReply, mounts map[string]protocol.Handler) *protocol.Error {
	pending := make(map[string]bool, len(mounts))
	for name := range mounts {
		pending[name] = true
	}
	for len(pending) > 0 {
		select {
		case got := <-replies:
			delete(pending, got.mount)
			if err := m.add(got.mount, got.reply); err != nil {
				return err
			}
		case <-wait.Done():
			for name := range pending {
				m.addError(name, protocol.KindTimeout, "the mount did not answer before the deadline")
			}
			return nil
		}
	}
	return nil
}

// add adds the search reply of the mount named mount, with its ids and paths prefixed by the mount name.
// It keeps the mount's best limit hits, and returns an error only when the search is narrowed and the mount found no such branch.
func (m *merge) add(mount string, reply protocol.Reply) *protocol.Error {
	if !reply.OK {
		err := prefixError(mount, reply.Error)
		if m.narrowed && err.Kind == protocol.KindNotFound {
			return err
		}
		// A mount that fails as a whole gets one entry under its own name, whatever path its error names.
		m.addError(mount, err.Kind, err.Message)
		return nil
	}
	var result protocol.SearchResult
	if err := reply.Decode(&result); err != nil {
		m.addError(mount, protocol.KindBadReply, err.Error())
		return nil
	}
	hits := m.ranked(mount, result.Hits)
	if len(hits) > m.limit {
		hits = hits[:m.limit]
		m.truncated = true
	}
	m.truncated = m.truncated || result.Truncated
	m.hits = append(m.hits, hits...)
	for _, e := range result.Errors {
		m.addError(join(mount, e.Path), e.Kind, e.Message)
	}
	return nil
}

// addError adds a branch error with its strings cleaned, because path, kind and message can all come from a mount.
func (m *merge) addError(path string, kind protocol.Kind, message string) {
	m.errors = append(m.errors, protocol.BranchError{
		Path:    withoutControl(path),
		Kind:    protocol.Kind(withoutControl(string(kind))),
		Message: protocol.Clean(message, protocol.MaxErrorMessageRunes),
	})
}

// ranked returns the hits of the mount named mount with full ids, cleaned, scored and sorted.
// It drops a hit whose id is not a valid path, and a hit with score 0 when the query has terms.
func (m *merge) ranked(mount string, hits []protocol.Hit) []protocol.Hit {
	var kept []protocol.Hit
	for _, hit := range hits {
		id := join(mount, hit.ID)
		if _, err := protocol.ParsePath(id); hit.ID == "" || err != nil {
			continue
		}
		cleaned := protocol.Hit{
			ID:      id,
			Title:   protocol.Clean(hit.Title, protocol.MaxTitleRunes),
			Summary: protocol.Clean(hit.Summary, protocol.MaxSummaryRunes),
		}
		cleaned.Score = score(m.terms, cleaned.ID, cleaned.Title, cleaned.Summary)
		if len(m.terms) > 0 && cleaned.Score == 0 {
			continue
		}
		kept = append(kept, cleaned)
	}
	sortHits(kept)
	return kept
}

// result returns the merged search result: the best limit hits of all mounts, and the branch errors in path order.
func (m *merge) result() protocol.SearchResult {
	sortHits(m.hits)
	if len(m.hits) > m.limit {
		m.hits = m.hits[:m.limit]
		m.truncated = true
	}
	slices.SortFunc(m.errors, func(a, b protocol.BranchError) int { return strings.Compare(a.Path, b.Path) })
	return protocol.SearchResult{Hits: append([]protocol.Hit{}, m.hits...), Errors: m.errors, Truncated: m.truncated}
}

// sortHits sorts hits by score, highest first, then by id in byte order.
func sortHits(hits []protocol.Hit) {
	slices.SortFunc(hits, func(a, b protocol.Hit) int {
		if c := cmp.Compare(b.Score, a.Score); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
}

// queryTerms returns the distinct words of query in order, at most maxQueryTerms of them.
func queryTerms(query string) []string {
	var terms []string
	for _, word := range words(query) {
		if len(terms) == maxQueryTerms {
			break
		}
		if !slices.Contains(terms, word) {
			terms = append(terms, word)
		}
	}
	return terms
}

// score returns how well a hit matches terms, from 0 to 1 and rounded to 3 decimals, and 1 for no terms.
// A term scores 2 on a word of id or title, 1 on a word of summary only, and a term matches a word that starts with it.
func score(terms []string, id, title, summary string) float64 {
	if len(terms) == 0 {
		return 1
	}
	strong := append(words(id), words(title)...)
	weak := words(summary)
	points := 0
	for _, term := range terms {
		switch {
		case anyStartsWith(strong, term):
			points += 2
		case anyStartsWith(weak, term):
			points++
		}
	}
	return math.Round(float64(points)/float64(2*len(terms))*1000) / 1000
}

// words returns s in lower case, split on every rune that is not a letter or a digit.
// For an id this splits the segments and also each segment on "-" and "_".
func words(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

func anyStartsWith(words []string, prefix string) bool {
	return slices.ContainsFunc(words, func(word string) bool { return strings.HasPrefix(word, prefix) })
}
