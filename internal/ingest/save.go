package ingest

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

// save writes a prepared batch in the caller's transaction. Every step handles the whole
// batch at once, so the number of round trips does not depend on its size.
func save(ctx context.Context, tx pgx.Tx, tenantID string, receivedAt time.Time, p *prepared) error {
	// One message per tenant at a time. Otherwise two uploads of the same record could both
	// miss the other's version and leave a mix of the two. Row locks cannot help with rows
	// that do not exist yet.
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('vitalsink ingest ' || $1, 0))", tenantID); err != nil {
		return err
	}
	s := saver{ctx: ctx, tx: tx, tenant: tenantID, dirty: map[mark]bool{}}
	if len(p.versions) > 0 {
		if err := s.data(p); err != nil {
			return err
		}
	}
	// After the data, because a deletion in the same message is the final word.
	gone, err := s.replaced(p.snapshots)
	if err != nil {
		return fmt.Errorf("replaced sessions: %w", err)
	}
	if gone = append(gone, p.deletions...); len(gone) > 0 {
		if err := s.deletions(receivedAt, gone); err != nil {
			return err
		}
	}
	return s.markDirty()
}

type mark struct {
	source int64
	metric int16
	day    time.Time
}

type saver struct {
	ctx    context.Context
	tx     pgx.Tx
	tenant string
	dirty  map[mark]bool
}

// versions are records, and for each the version below which its rows get hidden.
type versions struct {
	sources []int64
	ids     []string
	before  []time.Time
}

func (v *versions) add(source int64, id string, before time.Time) {
	v.sources, v.ids, v.before = append(v.sources, source), append(v.ids, id), append(v.before, before)
}

func (s *saver) data(p *prepared) error {
	sources, err := s.sources(p)
	if err != nil {
		return err
	}
	skip, replaced, err := s.compare(p.versions, sources)
	if err != nil {
		return err
	}
	for k := range skip {
		p.result.Outdated = append(p.result.Outdated, k.id)
	}
	rows := slices.DeleteFunc(slices.Clone(p.readings), func(r readingRow) bool { return skip[r.record] })
	rows, expired, err := s.dropExpired(rows, sources)
	if err != nil {
		return fmt.Errorf("expired days: %w", err)
	}
	p.result.Expired = len(expired)
	if err := s.rememberExpired(expired, sources, replaced); err != nil {
		return fmt.Errorf("expired records: %w", err)
	}
	newReadings, err := s.readings(rows, sources)
	if err != nil {
		return fmt.Errorf("readings: %w", err)
	}
	newSessions, err := s.sessions(p.sessions, sources, skip)
	if err != nil {
		return fmt.Errorf("sessions: %w", err)
	}
	p.result.New = newReadings + newSessions
	// Whatever the new version still contains has its number by now. The rest goes.
	return s.hide(replaced)
}

// sources returns the ids of all sources in the batch and creates the missing ones, in the
// order of the batch. The one with the lowest id is shown first until the person ranks them.
func (s *saver) sources(p *prepared) (map[Source]int64, error) {
	ids := map[Source]int64{}
	var provider, device, app []string
	add := func(src Source) {
		if _, ok := ids[src]; !ok {
			ids[src] = 0
			provider, device, app = append(provider, src.Provider), append(device, src.Device), append(app, src.App)
		}
	}
	for _, r := range p.readings {
		add(r.record.source)
	}
	for _, e := range p.sessions {
		add(e.Source)
	}
	rows, err := s.tx.Query(s.ctx, `
		WITH want AS (SELECT * FROM unnest($2::text[], $3::text[], $4::text[]) WITH ORDINALITY w(provider, device, app, n)),
		added AS (
			INSERT INTO source (tenant_id, provider, device, app)
			SELECT $1, w.provider, w.device, w.app FROM want w
			WHERE NOT EXISTS (SELECT FROM source s WHERE s.tenant_id = $1 AND (s.provider, s.device, s.app) = (w.provider, w.device, w.app))
			ORDER BY w.n
			RETURNING id, provider, device, app)
		SELECT * FROM added
		UNION ALL
		SELECT s.id, w.provider, w.device, w.app FROM want w JOIN source s USING (provider, device, app) WHERE s.tenant_id = $1`,
		s.tenant, provider, device, app)
	if err != nil {
		return nil, err
	}
	var id int64
	var src Source
	_, err = pgx.ForEachRow(rows, []any{&id, &src.Provider, &src.Device, &src.App}, func() error {
		ids[src] = id
		return nil
	})
	return ids, err
}

// newestVersion looks up record k in every month, because a correction can move it.
// Hidden rows count too: they show which version was seen. LATERAL keeps the planner on
// the index instead of reading all readings for a large batch.
const newestVersion = `LATERAL (SELECT max(v) AS version FROM (
		SELECT r.record_version FROM reading r
		WHERE r.tenant_id = $1 AND r.source_id = k.source_id AND r.record_id = k.record_id
		UNION ALL
		SELECT e.record_version FROM session e
		WHERE e.tenant_id = $1 AND e.source_id = k.source_id AND e.record_id = k.record_id
		UNION ALL
		SELECT g.record_version FROM expired_record g
		WHERE g.tenant_id = $1 AND g.source_id = k.source_id AND g.record_id = k.record_id) x(v))`

// compare finds the records that are older than what is known or deleted, and those that
// replace an older version.
func (s *saver) compare(records map[recordKey]time.Time, sources map[Source]int64) (skip map[recordKey]bool, replaced versions, err error) {
	keys := make([]recordKey, 0, len(records))
	var all versions
	var providers []string
	for k, version := range records {
		keys = append(keys, k)
		all.add(sources[k.source], k.id, version)
		providers = append(providers, k.source.Provider)
	}
	rows, err := s.tx.Query(s.ctx, `
		SELECT k.n, known.version, d.before_version
		FROM unnest($2::bigint[], $3::text[], $4::text[]) WITH ORDINALITY k(source_id, record_id, provider, n)
		CROSS JOIN `+newestVersion+` known
		LEFT JOIN deleted_record d ON d.tenant_id = $1 AND d.provider = k.provider AND d.record_id = k.record_id
		WHERE known.version IS NOT NULL OR d.before_version IS NOT NULL`,
		s.tenant, all.sources, all.ids, providers)
	if err != nil {
		return nil, versions{}, err
	}
	skip = map[recordKey]bool{}
	var n int
	var known, deleted *time.Time
	_, err = pgx.ForEachRow(rows, []any{&n, &known, &deleted}, func() error {
		k := keys[n-1]
		version := records[k]
		switch {
		case known != nil && version.Before(*known), deleted != nil && version.Before(*deleted):
			skip[k] = true
		case known != nil && version.After(*known):
			replaced.add(sources[k.source], k.id, version)
		}
		return nil
	})
	return skip, replaced, err
}

// dropExpired takes out the readings of days that retention has deleted. Their summaries are
// final, and a reading next to them would look like the whole day. The lock taken by save
// keeps retention from deleting another day before this transaction ends.
func (s *saver) dropExpired(rows []readingRow, sources map[Source]int64) (kept, expired []readingRow, err error) {
	source, metric := make([]int64, len(rows)), make([]int16, len(rows))
	start, offset := make([]time.Time, len(rows)), make([]*int16, len(rows))
	for i, r := range rows {
		source[i], metric[i], start[i], offset[i] = sources[r.record.source], r.metric, r.start, r.offset
	}
	found, err := s.tx.Query(s.ctx, `
		SELECT u.n FROM unnest($2::bigint[], $3::smallint[], $4::timestamptz[], $5::smallint[])
			WITH ORDINALITY u(source_id, metric_id, start_at, offset_minutes, n)
		JOIN tenant t ON t.id = $1
		JOIN expired_day e ON e.tenant_id = $1 AND e.source_id = u.source_id AND e.metric_id = u.metric_id
			AND e.day = local_day(u.start_at, u.offset_minutes, t.time_zone)`,
		s.tenant, source, metric, start, offset)
	if err != nil {
		return nil, nil, err
	}
	numbers, err := pgx.CollectRows(found, pgx.RowTo[int64])
	if err != nil || len(numbers) == 0 {
		return rows, nil, err
	}
	drop := make(map[int64]bool, len(numbers))
	for _, n := range numbers {
		drop[n] = true
	}
	for i, r := range rows {
		if drop[int64(i)+1] {
			expired = append(expired, r)
		} else {
			kept = append(kept, r)
		}
	}
	return kept, expired, nil
}

// rememberExpired notes the version of a record that moved to a deleted day. No row shows it,
// and a repeated upload of the version before would bring that one back.
func (s *saver) rememberExpired(expired []readingRow, sources map[Source]int64, replaced versions) error {
	type key struct {
		source int64
		id     string
	}
	moved := map[key]bool{}
	for _, r := range expired {
		moved[key{sources[r.record.source], r.record.id}] = true
	}
	var v versions
	for i, id := range replaced.ids {
		if moved[key{replaced.sources[i], id}] {
			v.add(replaced.sources[i], id, replaced.before[i])
		}
	}
	if len(v.ids) == 0 {
		return nil
	}
	_, err := s.tx.Exec(s.ctx, `INSERT INTO expired_record AS e (tenant_id, source_id, record_id, record_version)
		SELECT $1, u.* FROM unnest($2::bigint[], $3::text[], $4::timestamptz[]) u
		ON CONFLICT (tenant_id, source_id, record_id) DO UPDATE
		SET record_version = greatest(e.record_version, excluded.record_version)`, s.tenant, v.sources, v.ids, v.before)
	return err
}

// readings returns how many were not known before.
func (s *saver) readings(rows []readingRow, sources map[Source]int64) (int, error) {
	var (
		source              []int64
		metric              []int16
		start, end, version []time.Time
		value               []float64
		offset              []*int16
		record              []string
	)
	for _, r := range rows {
		source, metric = append(source, sources[r.record.source]), append(metric, r.metric)
		start, end, version = append(start, r.start), append(end, r.end), append(version, r.version)
		value, offset, record = append(value, r.value), append(offset, r.offset), append(record, r.record.id)
	}
	if len(source) == 0 {
		return 0, nil
	}
	// A repeated upload changes nothing, so it writes and marks nothing. A new offset can
	// move a reading to another day, so the old day is marked too.
	return s.write(`
		WITH up AS (
			INSERT INTO reading AS r (tenant_id, source_id, metric_id, start_at, end_at, value, offset_minutes, record_id, record_version)
			SELECT $1, u.* FROM unnest($2::bigint[], $3::smallint[], $4::timestamptz[], $5::timestamptz[],
				$6::float8[], $7::smallint[], $8::text[], $9::timestamptz[]) u
			ON CONFLICT (tenant_id, source_id, metric_id, start_at, record_id) DO UPDATE
			SET end_at = excluded.end_at, value = excluded.value, offset_minutes = excluded.offset_minutes,
				record_version = excluded.record_version, deleted_at = NULL
			WHERE (r.end_at, r.value, r.offset_minutes, r.record_version, r.deleted_at)
				IS DISTINCT FROM (excluded.end_at, excluded.value, excluded.offset_minutes, excluded.record_version, NULL)
			RETURNING new.source_id, new.metric_id, new.start_at,
				old.tenant_id IS NOT NULL AS existed, old.offset_minutes AS old_offset, new.offset_minutes AS new_offset,
				(old.end_at, old.value, old.offset_minutes, old.deleted_at)
					IS DISTINCT FROM (new.end_at, new.value, new.offset_minutes, NULL) AS changed)
		SELECT source_id, metric_id, local_day(start_at, o.minutes, t.time_zone), count(*) FILTER (WHERE NOT existed)
		FROM up CROSS JOIN tenant t
		CROSS JOIN LATERAL (VALUES (true, new_offset), (existed, old_offset)) o(applies, minutes)
		WHERE t.id = $1 AND changed AND o.applies GROUP BY 1, 2, 3`,
		source, metric, start, end, value, offset, record, version)
}

// sessionDay finds the metric and the day a session s counts for.
const sessionDay = `m.id, local_day(CASE s.kind WHEN 'sleep' THEN s.end_at ELSE s.start_at END, s.offset_minutes, t.time_zone)`

func (s *saver) sessions(rows []sessionRow, sources map[Source]int64, skip map[recordKey]bool) (int, error) {
	var (
		source                             []int64
		kind, activity, record             []string
		start, end, version                []time.Time
		offset                             []*int16
		details                            []*string
		stageSource                        []int64
		stageRecord, stage                 []string
		stageStart, stageEnd, stageVersion []time.Time
	)
	for _, r := range rows {
		if skip[recordKey{r.Source, r.ID}] {
			continue
		}
		id := sources[r.Source]
		source, kind, activity = append(source, id), append(kind, r.Kind), append(activity, r.Activity)
		start, end, offset = append(start, r.Start), append(end, r.End), append(offset, r.offset)
		record, version = append(record, r.ID), append(version, r.Version)
		var d *string
		if r.Details != nil {
			d = new(string(r.Details))
		}
		details = append(details, d)
		for _, st := range r.Stages {
			stageSource, stageRecord, stageVersion = append(stageSource, id), append(stageRecord, r.ID), append(stageVersion, r.Version)
			stage, stageStart, stageEnd = append(stage, st.Name), append(stageStart, st.Start), append(stageEnd, st.End)
		}
	}
	if len(source) == 0 {
		return 0, nil
	}
	// A part with the same version only adds, whichever part comes first. Days are marked
	// even when nothing changed, because the stages below may have.
	added, err := s.write(`
		WITH up AS (
			INSERT INTO session AS s (tenant_id, source_id, kind, activity, start_at, end_at, offset_minutes, details, record_id, record_version)
			SELECT $1, u.source_id, u.kind, nullif(u.activity, ''), u.start_at, u.end_at, u.offset_minutes, u.details::jsonb, u.record_id, u.record_version
			FROM unnest($2::bigint[], $3::text[], $4::text[], $5::timestamptz[], $6::timestamptz[], $7::smallint[], $8::text[], $9::text[], $10::timestamptz[])
				u(source_id, kind, activity, start_at, end_at, offset_minutes, details, record_id, record_version)
			ON CONFLICT (tenant_id, source_id, record_id) DO UPDATE
			SET (kind, activity, start_at, end_at, offset_minutes, details, record_version, deleted_at) = (
				SELECT excluded.kind,
					CASE WHEN part THEN coalesce(excluded.activity, s.activity) ELSE excluded.activity END,
					CASE WHEN part THEN least(excluded.start_at, s.start_at) ELSE excluded.start_at END,
					CASE WHEN part THEN greatest(excluded.end_at, s.end_at) ELSE excluded.end_at END,
					CASE WHEN part THEN coalesce(excluded.offset_minutes, s.offset_minutes) ELSE excluded.offset_minutes END,
					-- A source can send the route of a workout later, and the rest again without it.
					CASE WHEN part AND jsonb_typeof(s.details) = 'object' AND jsonb_typeof(excluded.details) = 'object'
						THEN s.details || excluded.details
						WHEN part THEN coalesce(excluded.details, s.details) ELSE excluded.details END,
					excluded.record_version, NULL::timestamptz
				FROM (SELECT excluded.record_version = s.record_version) p(part))
			RETURNING old.source_id AS old_source, old.kind AS old_kind, old.start_at AS old_start, old.end_at AS old_end, old.offset_minutes AS old_offset,
				new.source_id, new.kind, new.start_at, new.end_at, new.offset_minutes)
		SELECT s.source_id, `+sessionDay+`, count(*) FILTER (WHERE up.old_source IS NULL)
		FROM up CROSS JOIN tenant t
		CROSS JOIN LATERAL (VALUES (up.source_id, up.kind, up.start_at, up.end_at, up.offset_minutes),
			(old_source, old_kind, old_start, old_end, old_offset)) s(source_id, kind, start_at, end_at, offset_minutes)
		JOIN metric m ON m.name = s.kind || '_duration'
		WHERE t.id = $1 GROUP BY 1, 2, 3`,
		source, kind, activity, start, end, offset, details, record, version)
	if err != nil || len(stage) == 0 {
		return added, err
	}
	_, err = s.tx.Exec(s.ctx, `
		INSERT INTO session_stage AS g (tenant_id, session_id, start_at, end_at, stage, record_version)
		SELECT $1, s.id, u.start_at, u.end_at, u.stage, u.record_version
		FROM unnest($2::bigint[], $3::text[], $4::timestamptz[], $5::timestamptz[], $6::text[], $7::timestamptz[])
			u(source_id, record_id, start_at, end_at, stage, record_version)
		JOIN session s ON s.tenant_id = $1 AND s.source_id = u.source_id AND s.record_id = u.record_id
		ON CONFLICT (tenant_id, session_id, start_at) DO UPDATE
		SET end_at = excluded.end_at, stage = excluded.stage, record_version = excluded.record_version, deleted_at = NULL`,
		s.tenant, stageSource, stageRecord, stageStart, stageEnd, stage, stageVersion)
	return added, err
}

// replaced finds the sessions that a snapshot leaves out. They become ordinary deletions, so
// a replay of the message that brought them does not bring them back.
func (s *saver) replaced(snapshots []Snapshot) ([]Deletion, error) {
	var gone []Deletion
	for _, n := range snapshots {
		rows, err := s.tx.Query(s.ctx, `
			SELECT o.provider, e.record_id FROM session e JOIN source o ON o.tenant_id = e.tenant_id AND o.id = e.source_id
			WHERE e.tenant_id = $1 AND (o.provider, o.device, o.app) = ($2, $3, $4) AND e.kind = $5
				AND e.start_at >= $6 AND e.end_at <= $7 AND e.record_version < $8 AND e.deleted_at IS NULL`,
			s.tenant, n.Source.Provider, n.Source.Device, n.Source.App, n.Kind, n.Start, n.End, n.Version)
		if err != nil {
			return nil, err
		}
		found, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Deletion])
		if err != nil {
			return nil, err
		}
		gone = append(gone, found...)
	}
	return gone, nil
}

// deletions remembers each deletion and hides the records.
//
// A deletion says neither when it happened nor which version it means. It covers every
// version up to the time it was received, and all versions known at that moment, in case the
// clock of the phone is ahead. A deletion that was already applied keeps its limit, so a
// replay cannot hide a record that came back later.
func (s *saver) deletions(receivedAt time.Time, deletions []Deletion) error {
	var providers, ids []string
	seen := map[Deletion]bool{}
	for _, d := range deletions {
		if !seen[d] {
			seen[d] = true
			providers, ids = append(providers, d.Provider), append(ids, d.RecordID)
		}
	}
	_, err := s.tx.Exec(s.ctx, `
		INSERT INTO deleted_record AS d (tenant_id, provider, record_id, reported_at, before_version)
		SELECT $1, q.provider, q.record_id, $4, greatest($4, (
				SELECT max(known.version) FROM (
					SELECT s.id AS source_id, q.record_id FROM source s WHERE s.tenant_id = $1 AND s.provider = q.provider) k
				CROSS JOIN `+newestVersion+` known)) + interval '1 microsecond'
		FROM unnest($2::text[], $3::text[]) q(provider, record_id)
		ON CONFLICT (tenant_id, provider, record_id) DO UPDATE
		SET reported_at = excluded.reported_at, before_version = greatest(d.before_version, excluded.before_version)
		WHERE d.reported_at < excluded.reported_at`,
		s.tenant, providers, ids, receivedAt)
	if err != nil {
		return fmt.Errorf("deletions: %w", err)
	}
	rows, err := s.tx.Query(s.ctx, `
		SELECT s.id, d.record_id, d.before_version
		FROM unnest($2::text[], $3::text[]) q(provider, record_id)
		JOIN deleted_record d ON d.tenant_id = $1 AND d.provider = q.provider AND d.record_id = q.record_id
		JOIN source s ON s.tenant_id = $1 AND s.provider = q.provider`, s.tenant, providers, ids)
	if err != nil {
		return err
	}
	var hidden versions
	var source int64
	var id string
	var before time.Time
	_, err = pgx.ForEachRow(rows, []any{&source, &id, &before}, func() error {
		hidden.add(source, id, before)
		return nil
	})
	if err != nil {
		return err
	}
	return s.hide(hidden)
}

// hide marks the rows of records that are older than the given versions.
func (s *saver) hide(v versions) error {
	if len(v.ids) == 0 {
		return nil
	}
	_, err := s.write(`
		WITH h AS (SELECT * FROM unnest($2::bigint[], $3::text[], $4::timestamptz[]) h(source_id, record_id, before)),
		r AS (
			UPDATE reading r SET deleted_at = now() FROM h
			WHERE r.tenant_id = $1 AND r.source_id = h.source_id AND r.record_id = h.record_id
				AND r.record_version < h.before AND r.deleted_at IS NULL
			RETURNING r.source_id, r.metric_id, r.start_at, r.offset_minutes),
		s AS (
			UPDATE session s SET deleted_at = now() FROM h
			WHERE s.tenant_id = $1 AND s.source_id = h.source_id AND s.record_id = h.record_id
				AND s.record_version < h.before AND s.deleted_at IS NULL
			RETURNING s.source_id, s.kind, s.start_at, s.end_at, s.offset_minutes),
		g AS (
			UPDATE session_stage g SET deleted_at = now()
			FROM h JOIN session s ON s.tenant_id = $1 AND s.source_id = h.source_id AND s.record_id = h.record_id
			WHERE g.tenant_id = $1 AND g.session_id = s.id AND g.record_version < h.before AND g.deleted_at IS NULL)
		SELECT r.source_id, r.metric_id, local_day(r.start_at, r.offset_minutes, t.time_zone), 0::bigint
		FROM r CROSS JOIN tenant t WHERE t.id = $1
		UNION
		SELECT s.source_id, `+sessionDay+`, 0::bigint
		FROM s CROSS JOIN tenant t JOIN metric m ON m.name = s.kind || '_duration' WHERE t.id = $1`,
		v.sources, v.ids, v.before)
	if err != nil {
		return fmt.Errorf("hide old rows: %w", err)
	}
	return nil
}

// write runs a statement that returns the source, metric and day of everything it changed,
// and how much of it is new. It returns the sum of the last.
func (s *saver) write(sql string, args ...any) (int, error) {
	rows, err := s.tx.Query(s.ctx, sql, append([]any{s.tenant}, args...)...)
	if err != nil {
		return 0, err
	}
	var m mark
	var added, sum int
	_, err = pgx.ForEachRow(rows, []any{&m.source, &m.metric, &m.day, &added}, func() error {
		s.dirty[m] = true
		sum += added
		return nil
	})
	return sum, err
}

// markDirty tells the summaries what to rebuild. The conflict has no columns on purpose:
// the key of dirty_period belongs to the summaries.
func (s *saver) markDirty() error {
	if len(s.dirty) == 0 {
		return nil
	}
	var source []int64
	var metric []int16
	var day []time.Time
	for m := range s.dirty {
		source, metric, day = append(source, m.source), append(metric, m.metric), append(day, m.day)
	}
	_, err := s.tx.Exec(s.ctx, `INSERT INTO dirty_period (tenant_id, source_id, metric_id, day)
		SELECT $1, u.* FROM unnest($2::bigint[], $3::smallint[], $4::date[]) u ORDER BY 2, 3, 4
		ON CONFLICT DO NOTHING`, s.tenant, source, metric, day)
	if err != nil {
		return fmt.Errorf("mark days: %w", err)
	}
	return nil
}
