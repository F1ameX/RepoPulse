-- +goose Up
ALTER TABLE analyzer.submissions
    ADD COLUMN expected_github_id text NOT NULL DEFAULT '',
    ADD COLUMN lease_until timestamptz;

-- +goose Down
ALTER TABLE analyzer.submissions DROP COLUMN lease_until, DROP COLUMN expected_github_id;
