package aghuser_test

import (
	"slices"
	"testing"
	"time"

	"github.com/AdguardTeam/AdGuardHome/internal/aghtest"
	"github.com/AdguardTeam/AdGuardHome/internal/aghuser"
	"github.com/AdguardTeam/golibs/errors"
	"github.com/AdguardTeam/golibs/testutil"
	"github.com/AdguardTeam/golibs/version"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
)

func TestDefaultDB(t *testing.T) {
	db := aghuser.NewDefaultDB()

	const (
		userWithIDPassRaw = "user_with_id_password"
		userSecondPassRaw = "user_second_password"
	)

	userWithIDPassHash, err := bcrypt.GenerateFromPassword(
		[]byte(userWithIDPassRaw),
		bcrypt.DefaultCost,
	)
	require.NoError(t, err)

	userSecondPassHash, err := bcrypt.GenerateFromPassword(
		[]byte(userSecondPassRaw),
		bcrypt.DefaultCost,
	)
	require.NoError(t, err)

	userWithIDPass := aghuser.NewDefaultPassword(string(userWithIDPassHash))
	userSecondPass := aghuser.NewDefaultPassword(string(userSecondPassHash))

	var (
		userWithID = &aghuser.User{
			ID:       aghuser.NewUserID(),
			Login:    "user_with_id",
			Password: userWithIDPass,
		}
		userSecond = &aghuser.User{
			ID:       aghuser.NewUserID(),
			Login:    "user_second",
			Password: userSecondPass,
		}
		userDuplicateLogin = &aghuser.User{
			ID:       aghuser.NewUserID(),
			Login:    userWithID.Login,
			Password: userWithIDPass,
		}
	)

	ctx := testutil.ContextWithTimeout(t, testTimeout)

	err = db.Create(ctx, userWithID)
	require.NoError(t, err)

	err = db.Create(ctx, userSecond)
	require.NoError(t, err)

	err = db.Create(ctx, userDuplicateLogin)
	assert.ErrorIs(t, err, errors.ErrDuplicated)

	got, err := db.ByUUID(ctx, userWithID.ID)
	require.NoError(t, err)

	assert.Equal(t, userWithID, got)
	assert.True(t, got.Password.Authenticate(ctx, userWithIDPassRaw))

	got, err = db.ByLogin(ctx, userSecond.Login)
	require.NoError(t, err)

	assert.Equal(t, userSecond, got)
	assert.True(t, got.Password.Authenticate(ctx, userSecondPassRaw))

	users, err := db.All(ctx)
	require.NoError(t, err)

	assert.Len(t, users, 2)
	assert.Equal(t, []*aghuser.User{userSecond, userWithID}, users)
}

func TestDefaultDB_ByLoginPass_timing(t *testing.T) {
	// NOTE:  This test measures wall-clock time.  Do not run it in parallel
	// with other tests, since CPU contention adds noise to the measurements.

	const (
		login = aghuser.Login("user")
		pass  = "password"
	)

	cost := bcrypt.DefaultCost
	deltaFactor := 0.1
	numIter := 50
	outlierDivisor := 10
	if version.RaceEnabled {
		cost = bcrypt.MinCost
		deltaFactor *= 2
		numIter *= 4
		outlierDivisor = 7
	}

	// Use a lower cost to be able to have more samples
	hash, err := bcrypt.GenerateFromPassword([]byte(pass), cost)
	require.NoError(t, err)

	db := aghuser.NewDefaultDB()
	ctx := testutil.ContextWithTimeout(t, testTimeout)
	require.NoError(t, db.Create(ctx, &aghuser.User{
		ID:       aghuser.NewUserID(),
		Login:    login,
		Password: aghuser.NewDefaultPassword(string(hash)),
	}))

	measure := func(login aghuser.Login, pass string, wantErr error) (avg time.Duration) {
		t.Helper()

		results := make([]time.Duration, 0, numIter)
		for range numIter {
			ctx = testutil.ContextWithTimeout(t, testTimeout)

			start := time.Now()
			_, err = db.ByLoginPass(ctx, login, pass)
			results = append(results, time.Since(start))

			require.ErrorIs(t, err, wantErr)
		}

		// Remove some outliers from either side.
		slices.Sort(results)
		results = results[numIter/outlierDivisor : len(results)-numIter/outlierDivisor]

		var total time.Duration
		for _, r := range results {
			total += r
		}

		return total / time.Duration(len(results))
	}

	absent := measure("absent", pass, nil)
	proper := measure(login, pass, nil)
	wrong := measure(login, "wrong", aghuser.ErrUnauthenticated)

	// Each path runs one bcrypt comparison.  Allow a few percent of the slowest
	// measurement as the delta for scheduling noise.
	delta := time.Duration(float64(max(absent, wrong, proper)) * deltaFactor)
	t.Logf("absent:%s proper:%s wrong:%s want_delta:%s\n", absent, proper, wrong, delta)

	aghtest.AssertDurationInDeltaf(t, absent, proper, delta, "absent vs. proper")
	aghtest.AssertDurationInDeltaf(t, absent, wrong, delta, "absent vs. wrong")
	aghtest.AssertDurationInDeltaf(t, proper, wrong, delta, "proper vs. wrong")
}
