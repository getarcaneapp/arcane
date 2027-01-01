-- +goose Up
ALTER TABLE projects DROP CONSTRAINT IF EXISTS stacks_table_dir_name_key;

-- +goose Down
UPDATE projects SET dir_name = NULL
WHERE id IN (
    SELECT id FROM (
        SELECT id, ROW_NUMBER() OVER (PARTITION BY dir_name ORDER BY created_at, id) AS position
        FROM projects WHERE dir_name IS NOT NULL
    ) AS ranked WHERE position > 1
);
ALTER TABLE projects ADD CONSTRAINT stacks_table_dir_name_key UNIQUE (dir_name);
