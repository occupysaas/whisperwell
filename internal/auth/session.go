package auth

import "net/http"

// Session is the one that a request came with.
type Session struct {
	accounts *Service
	request  *http.Request
	user     int64
	// Hash is its key in the database.
	Hash []byte
}

// Lasts says whether the session still lets its account in. Asking doesn't make
// it last longer.
func (s Session) Lasts() (bool, error) {
	user, ok, err := s.accounts.user(s.request)
	return ok && user.ID == s.user, err
}

// RequireSession is Require for what belongs to a browser. It refuses API tokens.
func (s *Service) RequireSession(h func(http.ResponseWriter, *http.Request, User, Session) error) http.HandlerFunc {
	return s.Require(signedInOnly(func(w http.ResponseWriter, r *http.Request, u User) error {
		cookie, err := r.Cookie(cookieName)
		if err != nil {
			return errSignIn
		}
		return h(w, r, u, Session{s, r, u.ID, hashSecret(cookie.Value)})
	}))
}
