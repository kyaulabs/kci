package controller

import (
	"context"
	"database/sql"
	"errors"
)

var errUnchanged = errors.New("unchanged GitHub ref")

// An idle tick discovers at most one outbound head. Reserve with a longer
// retry delay on errors. Neither admission nor dispatch reads this cache.
func (s service) poll(ctx context.Context) error {
	tx, err := s.begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	a := subject{mode: "outbound"}
	var etag, sha string
	err = tx.QueryRowContext(ctx, `WITH ready AS (
		SELECT r.id,r.version,r.github_installation,r.github_org,r.github_name,r.ref FROM repositories r
		LEFT JOIN github_poll c ON c.repository=r.id, installation i
		WHERE i.name=$1 AND NOT i.paused AND r.github_mode='outbound' AND ($2::bigint=0 OR r.id=$2)
		AND (c.version IS DISTINCT FROM r.version OR c.retry<=clock_timestamp())
		ORDER BY c.retry NULLS FIRST,r.id LIMIT 1
	), reserved AS (
		INSERT INTO github_poll AS c(repository,version,retry)
		SELECT id,version,clock_timestamp()+interval '5 minutes'+random()*interval '30 seconds' FROM ready
		ON CONFLICT(repository) DO UPDATE SET version=excluded.version,retry=excluded.retry,
		etag=CASE WHEN c.version=excluded.version THEN c.etag ELSE '' END,
		revision=CASE WHEN c.version=excluded.version THEN c.revision ELSE '' END
		WHERE c.version<>excluded.version OR c.retry<=clock_timestamp() RETURNING *
	) SELECT id,r.version,github_installation,github_org,github_name,ref,etag,revision
	FROM ready r JOIN reserved c ON c.repository=r.id`, s.instance, s.app.sandbox()).Scan(&a.repo, &a.repoVersion, &a.installation, &a.org, &a.name, &a.ref, &etag, &sha)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	token, err := s.app.token(ctx, a, map[string]string{"contents": "read"})
	if err != nil {
		return err
	}
	if err = s.app.repository(ctx, a, token); err != nil {
		return err
	}
	head, err := s.app.head(ctx, a, token, &etag)
	if err == nil {
		sha = head
	} else if !errors.Is(err, errUnchanged) {
		return err
	}
	_, err = s.db.ExecContext(ctx, `UPDATE github_poll SET revision=$3,etag=$4,
		retry=clock_timestamp()+interval '1 minute'+random()*interval '15 seconds'
		WHERE repository=$1 AND version=$2`, a.repo, a.repoVersion, sha, etag)
	return err
}
