package work

import (
	"testing"
	"time"

	"github.com/elster-works/funkbild/server/internal/testutil"
)

func TestExpiryBatches(t *testing.T) {
	pool := testutil.DB(t)
	ctx := t.Context()
	user := testutil.CreateUser(t, pool, testutil.UserOptions{})
	future := time.Now().Add(time.Hour).Truncate(time.Microsecond)
	testutil.Exec(t, pool, `insert into auth_session(user_id,token_hash,expires_at)
		select $1, i::text, case when i=0 then $2 else now() - i * interval '1 minute' end
		from generate_series(0,501) i`, user.ID, future)
	testutil.Exec(t, pool, `insert into auth_challenge(purpose,identifier,challenge,expires_at)
		select 'x','i',i::text, case when i=0 then $1 else now() - i * interval '1 minute' end
		from generate_series(0,501) i`, future)
	for table, key := range map[string]string{"auth_session": "token_hash", "auth_challenge": "challenge"} {
		run := NewExpiryWorker(pool, table, time.Hour, nil).opts.RunOne
		first, err := run(ctx)
		testutil.NoError(t, err)
		kept := testutil.Value[string](t, pool, `select string_agg(`+key+`, ',' order by expires_at) from `+table)
		if !first.Worked || kept != "1,0" {
			t.Fatalf("%s: first step returned %+v and kept %q", table, first, kept)
		}
		last, err := run(ctx)
		testutil.NoError(t, err)
		if last.Worked || !last.NextRunAt.Equal(future) {
			t.Fatalf("%s: expected next at %v, got %+v", table, future, last)
		}
		testutil.Exec(t, pool, `delete from `+table)
		empty, err := run(ctx)
		testutil.NoError(t, err)
		if empty != (RunResult{}) {
			t.Fatalf("%s: empty table, got %+v", table, empty)
		}
	}
}
