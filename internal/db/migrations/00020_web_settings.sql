-- +goose Up

-- For the state of the server in the web app. The table has one row for the whole install and
-- holds only times and a size. The size is left out, because nobody needs it there.
GRANT SELECT (last_success_at, last_error_at, last_copy_at) ON backup_state TO vitalsink_app;
