package aghuser

import (
	"context"
	"math"

	"github.com/AdguardTeam/golibs/errors"
	"github.com/AdguardTeam/golibs/validate"
	"golang.org/x/crypto/bcrypt"
)

// ErrUnauthenticated is returned when a user could not be authenticated with
// the provided credentials.
const ErrUnauthenticated errors.Error = "unauthenticated"

// Login is the type for web user logins.
//
// Strings should not be converted to Login directly.  Use [NewLogin] to create
// valid Logins.
type Login string

// NewLogin returns a valid web user login.  This should be preferred to a
// simple type conversion.
func NewLogin(s string) (l Login, err error) {
	if s == "" {
		return "", errors.ErrEmptyValue
	}

	err = validate.NoGreaterThan("login length", len(s), math.MaxUint16)
	if err != nil {
		// Don't wrap the error, because it's informative enough as is.
		return "", err
	}

	return Login(s), nil
}

// Password is an interface that defines methods for handling web user
// passwords.
type Password interface {
	// Authenticate returns true if the provided password is allowed.
	Authenticate(ctx context.Context, password string) (ok bool)

	// Hash returns a hashed representation of the web user password.
	Hash() (b []byte)
}

// DefaultPassword is the default bcrypt implementation of the [Password]
// interface.
type DefaultPassword struct {
	hash []byte
}

// NewDefaultPassword returns the new properly initialized *DefaultPassword.
func NewDefaultPassword(hash string) (p *DefaultPassword) {
	return &DefaultPassword{
		hash: []byte(hash),
	}
}

// type check
var _ Password = (*DefaultPassword)(nil)

// Authenticate implements the [Password] interface for *DefaultPassword.
func (p *DefaultPassword) Authenticate(ctx context.Context, passwd string) (ok bool) {
	return bcrypt.CompareHashAndPassword([]byte(p.hash), []byte(passwd)) == nil
}

// Hash implements the [Password] interface for *DefaultPassword.
func (p *DefaultPassword) Hash() (b []byte) {
	return p.hash
}
