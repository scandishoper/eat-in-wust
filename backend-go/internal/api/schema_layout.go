package api

import (
	"context"
	"fmt"
	"strings"
)

type SchemaLayout string

const (
	SchemaLayout0019 SchemaLayout = "0019"
	SchemaLayout0026 SchemaLayout = "0026"
)

// DetectSchemaLayout checks the objects visible to the API connection and
// records the layout for use by handlers and workers. Call it before serving.
func (a *App) DetectSchemaLayout(ctx context.Context) error {
	rows, err := a.DB.Query(ctx, `
		WITH expected(name, member, version) AS (VALUES
			('announcements', '', '0019'), ('canteens', '', '0019'),
			('catalog_submission_media', '', '0019'), ('catalog_submissions', '', '0019'),
			('comment_media', '', '0019'), ('comment_moderation_jobs', '', '0019'),
			('comment_replies', '', '0019'), ('comment_reports', '', '0019'),
			('comments', '', '0019'), ('dishes', '', '0019'),
			('experience_events', '', '0019'), ('floors', '', '0019'),
			('media_asset_variants', '', '0019'), ('media_assets', '', '0019'),
			('ratings', '', '0019'), ('reply_moderation_jobs', '', '0019'),
			('reply_notifications', '', '0019'), ('reply_reports', '', '0019'),
			('stall_cover_candidates', '', '0019'), ('stalls', '', '0019'),
			('user_identities', '', '0019'), ('user_sessions', '', '0019'), ('users', '', '0019'),
			('meal_records', '', '0026'), ('meal_record_media', '', '0026'),
			('comment_likes', '', '0026'), ('reply_likes', '', '0026'), ('comment_reads', '', '0026'),
			('comment_replies', 'branch_root_id', '0026'),
			('catalog_leads', '', '0026'), ('catalog_lead_requests', '', '0026'),
			('comment_create_requests', '', '0026'), ('ratings', 'score_changed_at', '0026'),
			('stalls', 'cover_mode', '0026'), ('stalls', 'cover_media_id', '0026'),
			('stalls', 'ops_revision', '0026'), ('dishes', 'ops_revision', '0026'),
			('catalog_operations', '', '0026'), ('homepage_layouts', '', '0026'),
			('comments', 'community_kind', '0026'), ('comments', 'related_dish_id', '0026'),
			('comments', 'related_stall_id', '0026'), ('comments', 'food_name', '0026'),
			('comments', 'profile_visible', '0026'), ('users', 'public_profile_id', '0026'),
			('community_create_requests', '', '0026'),
			('users', 'profile_opened_at', '0026'), ('users', 'profile_include_history', '0026'),
			('media_purpose', 'MEAL_RECORD', '0026'), ('media_purpose', 'STALL_COVER', '0026')
		)
		SELECT concat_ws('.', expected.name, nullif(member, '')), version,
			CASE
				WHEN expected.name = 'media_purpose' THEN EXISTS (
					SELECT 1 FROM pg_catalog.pg_enum
					WHERE enumtypid = pg_catalog.to_regtype(expected.name) AND enumlabel = member
				)
				WHEN member = '' THEN relation.oid IS NOT NULL
				ELSE EXISTS (
					SELECT 1 FROM pg_catalog.pg_attribute
					WHERE attrelid = relation.oid AND attname = member AND attnum > 0 AND NOT attisdropped
				)
			END
		FROM expected
		LEFT JOIN pg_catalog.pg_class relation
			ON relation.oid = pg_catalog.to_regclass(expected.name) AND relation.relkind IN ('r', 'p')
		UNION ALL
		SELECT concat_ws('.', relation_name, object_name), '0026',
			CASE kind
				WHEN 'constraint' THEN EXISTS (
					SELECT 1 FROM pg_catalog.pg_constraint
					WHERE conrelid = pg_catalog.to_regclass(relation_name)
					  AND conname = object_name AND convalidated
				)
				WHEN 'trigger' THEN EXISTS (
					SELECT 1 FROM pg_catalog.pg_trigger
					WHERE tgrelid = pg_catalog.to_regclass(relation_name)
					  AND tgname = object_name AND tgenabled <> 'D'
				)
			END
		FROM (VALUES
			('meal_records', 'meal_records_source_check', 'constraint'),
			('stalls', 'stalls_cover_mode_check', 'constraint'),
			('comments', 'comments_community_shape', 'constraint'),
			('comment_replies', 'comment_replies_branch_thread_fk', 'constraint'),
			('comment_replies', 'replies_branch_trigger', 'trigger'),
			('meal_record_media', 'meal_record_media_guard', 'trigger'),
			('stalls', 'stalls_catalog_before', 'trigger'),
			('stalls', 'stalls_catalog_after', 'trigger'),
			('dishes', 'dishes_catalog_before', 'trigger'),
			('dishes', 'dishes_catalog_after', 'trigger'),
			('ratings', 'ratings_track_score_activity', 'trigger')
		) AS production_objects(relation_name, object_name, kind)
		ORDER BY 2, 1`)
	if err != nil {
		return fmt.Errorf("detect schema layout: %w", err)
	}
	defer rows.Close()
	var missingBaseline, missingProduction []string
	var productionPresent int
	for rows.Next() {
		var name, version string
		var exists bool
		if err := rows.Scan(&name, &version, &exists); err != nil {
			return fmt.Errorf("read schema layout: %w", err)
		}
		switch {
		case version == "0019" && !exists:
			missingBaseline = append(missingBaseline, name)
		case version == "0026" && exists:
			productionPresent++
		case version == "0026":
			missingProduction = append(missingProduction, name)
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read schema layout: %w", err)
	}
	if len(missingBaseline) != 0 {
		return fmt.Errorf("incomplete 0019 baseline schema: missing %s", strings.Join(missingBaseline, ", "))
	}
	layout := SchemaLayout0019
	switch {
	case len(missingProduction) == 0:
		layout = SchemaLayout0026
	case productionPresent != 0:
		return fmt.Errorf("partial 0026 schema layout: missing %s", strings.Join(missingProduction, ", "))
	}
	if required := a.Config.RequiredSchemaLayout; required != "" && required != string(layout) {
		return fmt.Errorf("required schema layout %s, detected %s", required, layout)
	}
	a.schemaLayout = layout
	return nil
}

func (a *App) isProd0026() bool {
	return a.schemaLayout == SchemaLayout0026
}
