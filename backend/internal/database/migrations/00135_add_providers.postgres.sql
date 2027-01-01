-- +goose Up
CREATE TABLE IF NOT EXISTS providers (
    id text PRIMARY KEY,
    created_at timestamp with time zone NOT NULL,
    updated_at timestamp with time zone,
    name text NOT NULL,
    kind text NOT NULL,
    preset_id text NOT NULL DEFAULT '',
    definition text NOT NULL,
    inputs text NOT NULL DEFAULT '{}',
    credentials text NOT NULL DEFAULT '',
    path text NOT NULL DEFAULT '',
    key_prefix text NOT NULL DEFAULT '',
    all_environments boolean NOT NULL DEFAULT true,
    inject_into_containers boolean NOT NULL DEFAULT false,
    enabled boolean NOT NULL DEFAULT true,
    last_fetched_at timestamp with time zone,
    last_error text NOT NULL DEFAULT '',
    last_keys text NOT NULL DEFAULT '[]',
    last_key_count integer NOT NULL DEFAULT 0,
    last_skipped_key_count integer NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_providers_name ON providers (name);
CREATE TABLE IF NOT EXISTS provider_environments (
    provider_id text NOT NULL REFERENCES providers(id) ON DELETE CASCADE,
    environment_id text NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
    PRIMARY KEY (provider_id, environment_id)
);
CREATE INDEX IF NOT EXISTS idx_provider_environments_env ON provider_environments (environment_id);
UPDATE roles
SET permissions = permissions || (
    SELECT COALESCE(jsonb_agg(granted), '[]'::jsonb)
    FROM jsonb_array_elements_text('[
    "variables:providers:list", "variables:providers:read", "variables:providers:create",
    "variables:providers:update", "variables:providers:delete", "variables:providers:refresh"
]'::jsonb) AS granted
    WHERE NOT roles.permissions @> jsonb_build_array(granted)
)
WHERE roles.permissions @> '[
    "users:list", "users:read", "users:create", "users:update", "users:delete", "roles:list", "roles:read",
    "groups:list", "groups:read",
    "apikeys:list", "apikeys:read", "apikeys:create", "apikeys:update", "apikeys:delete", "federated:list",
    "federated:read", "federated:create", "federated:update", "federated:delete", "settings:read",
    "settings:update", "environments:list", "environments:read", "environments:create",
    "environments:update", "environments:delete", "environments:pair", "environments:sync",
    "environments:restart", "registries:list", "registries:read", "registries:create", "registries:update",
    "registries:delete", "registries:test", "registries:browse", "registries:delete-tags", "templates:list",
    "templates:read", "templates:create", "templates:update", "templates:delete", "variables:list",
    "variables:read", "variables:create", "variables:update", "variables:delete", "variables:sync",
    "git-repositories:list", "git-repositories:read", "git-repositories:create", "git-repositories:update",
    "git-repositories:delete", "git-repositories:test", "git-repositories:sync", "s3-destinations:list",
    "s3-destinations:read", "s3-destinations:create", "s3-destinations:update", "s3-destinations:delete",
    "s3-destinations:test", "s3-destinations:sync", "system-backups:list", "system-backups:read",
    "system-backups:create", "system-backups:update", "system-backups:delete", "system-backups:upload",
    "system-backups:restore", "system-backups:recovery-key", "events:list", "events:delete",
    "diagnostics:read", "diagnostics:profile", "containers:list", "containers:read", "containers:logs",
    "containers:create", "containers:start", "containers:stop", "containers:restart", "containers:redeploy",
    "containers:update", "containers:kill", "containers:pause", "containers:delete", "containers:exec",
    "containers:autoupdate", "projects:list", "projects:read", "projects:logs", "projects:create",
    "projects:update", "projects:deploy", "projects:jobs:run", "projects:backup", "projects:restore",
    "projects:down", "projects:restart", "projects:delete",
    "projects:archive", "projects:export", "images:list", "images:read", "images:pull", "images:push", "images:build",
    "images:tag", "images:commit", "images:prune", "images:delete", "images:upload", "images:patch",
    "volumes:list", "volumes:read", "volumes:create", "volumes:rename", "volumes:delete", "volumes:prune",
    "volumes:upload", "volumes:backup", "networks:list", "networks:read", "networks:create",
    "networks:delete", "networks:prune", "networks:connect", "networks:disconnect", "swarm:read",
    "swarm:update", "swarm:init", "swarm:join", "swarm:leave", "swarm:unlock", "swarm-services:list",
    "swarm-services:read", "swarm-services:create", "swarm-services:update", "swarm-services:delete",
    "swarm-services:logs", "swarm-stacks:list", "swarm-stacks:read", "swarm-stacks:create",
    "swarm-stacks:update", "swarm-stacks:delete", "swarm-nodes:list", "swarm-nodes:read",
    "swarm-nodes:update", "swarm-nodes:delete", "swarm-nodes:promote", "swarm-nodes:demote",
    "swarm-configs:list", "swarm-configs:read", "swarm-configs:create", "swarm-configs:update",
    "swarm-configs:delete", "swarm-secrets:list", "swarm-secrets:read", "swarm-secrets:create",
    "swarm-secrets:update", "swarm-secrets:delete", "podman:read", "podman:autoupdate", "podman-pods:list",
    "podman-pods:read", "podman-pods:create", "podman-pods:delete", "podman-pods:prune", "podman-pods:start",
    "podman-pods:stop", "podman-pods:restart", "podman-pods:pause", "podman-pods:kill",
    "podman-quadlets:list", "podman-quadlets:read", "podman-quadlets:create", "podman-quadlets:update",
    "podman-quadlets:delete", "podman-quadlets:start", "podman-quadlets:stop", "podman-quadlets:restart",
    "podman-secrets:list", "podman-secrets:read", "podman-secrets:create", "podman-secrets:update",
    "podman-secrets:delete", "podman-kube:read", "podman-kube:create", "podman-kube:delete", "gitops:list",
    "gitops:read", "gitops:create", "gitops:update", "gitops:delete", "gitops:sync", "gitops:lifecycle",
    "gitops:backup", "gitops:bidirectional", "webhooks:list", "webhooks:create", "webhooks:update",
    "webhooks:delete", "jobs:list", "jobs:read", "jobs:update", "jobs:run", "jobs:restart", "jobs:retry",
    "jobs:cancel", "jobs:ack", "notifications:list", "notifications:read", "notifications:update",
    "notifications:delete", "notifications:test", "system:read", "system:prune", "system:upgrade",
    "image-updates:list", "image-updates:read", "image-updates:check", "image-updates:apply",
    "vulnerabilities:list", "vulnerabilities:read", "vulnerabilities:scan", "vulnerabilities:update",
    "build-workspaces:list", "build-workspaces:read", "build-workspaces:create", "build-workspaces:delete",
    "activities:list", "activities:read", "activities:cancel", "activities:delete",
    "environment-settings:read", "environment-settings:update"
]'::jsonb;
INSERT INTO api_key_permissions (id, api_key_id, permission, environment_id, created_at)
SELECT gen_random_uuid()::text, admins.api_key_id, granted, admins.environment_id, CURRENT_TIMESTAMP
FROM (
    SELECT api_key_id, MIN(environment_id) AS environment_id
    FROM api_key_permissions
    WHERE COALESCE(environment_id, '') = ''
        AND permission IN (SELECT jsonb_array_elements_text('[
    "users:list", "users:read", "users:create", "users:update", "users:delete", "roles:list", "roles:read",
    "groups:list", "groups:read",
    "apikeys:list", "apikeys:read", "apikeys:create", "apikeys:update", "apikeys:delete", "federated:list",
    "federated:read", "federated:create", "federated:update", "federated:delete", "settings:read",
    "settings:update", "environments:list", "environments:read", "environments:create",
    "environments:update", "environments:delete", "environments:pair", "environments:sync",
    "environments:restart", "registries:list", "registries:read", "registries:create", "registries:update",
    "registries:delete", "registries:test", "registries:browse", "registries:delete-tags", "templates:list",
    "templates:read", "templates:create", "templates:update", "templates:delete", "variables:list",
    "variables:read", "variables:create", "variables:update", "variables:delete", "variables:sync",
    "git-repositories:list", "git-repositories:read", "git-repositories:create", "git-repositories:update",
    "git-repositories:delete", "git-repositories:test", "git-repositories:sync", "s3-destinations:list",
    "s3-destinations:read", "s3-destinations:create", "s3-destinations:update", "s3-destinations:delete",
    "s3-destinations:test", "s3-destinations:sync", "system-backups:list", "system-backups:read",
    "system-backups:create", "system-backups:update", "system-backups:delete", "system-backups:upload",
    "system-backups:restore", "system-backups:recovery-key", "events:list", "events:delete",
    "diagnostics:read", "diagnostics:profile", "containers:list", "containers:read", "containers:logs",
    "containers:create", "containers:start", "containers:stop", "containers:restart", "containers:redeploy",
    "containers:update", "containers:kill", "containers:pause", "containers:delete", "containers:exec",
    "containers:autoupdate", "projects:list", "projects:read", "projects:logs", "projects:create",
    "projects:update", "projects:deploy", "projects:jobs:run", "projects:backup", "projects:restore",
    "projects:down", "projects:restart", "projects:delete",
    "projects:archive", "projects:export", "images:list", "images:read", "images:pull", "images:push", "images:build",
    "images:tag", "images:commit", "images:prune", "images:delete", "images:upload", "images:patch",
    "volumes:list", "volumes:read", "volumes:create", "volumes:rename", "volumes:delete", "volumes:prune",
    "volumes:upload", "volumes:backup", "networks:list", "networks:read", "networks:create",
    "networks:delete", "networks:prune", "networks:connect", "networks:disconnect", "swarm:read",
    "swarm:update", "swarm:init", "swarm:join", "swarm:leave", "swarm:unlock", "swarm-services:list",
    "swarm-services:read", "swarm-services:create", "swarm-services:update", "swarm-services:delete",
    "swarm-services:logs", "swarm-stacks:list", "swarm-stacks:read", "swarm-stacks:create",
    "swarm-stacks:update", "swarm-stacks:delete", "swarm-nodes:list", "swarm-nodes:read",
    "swarm-nodes:update", "swarm-nodes:delete", "swarm-nodes:promote", "swarm-nodes:demote",
    "swarm-configs:list", "swarm-configs:read", "swarm-configs:create", "swarm-configs:update",
    "swarm-configs:delete", "swarm-secrets:list", "swarm-secrets:read", "swarm-secrets:create",
    "swarm-secrets:update", "swarm-secrets:delete", "podman:read", "podman:autoupdate", "podman-pods:list",
    "podman-pods:read", "podman-pods:create", "podman-pods:delete", "podman-pods:prune", "podman-pods:start",
    "podman-pods:stop", "podman-pods:restart", "podman-pods:pause", "podman-pods:kill",
    "podman-quadlets:list", "podman-quadlets:read", "podman-quadlets:create", "podman-quadlets:update",
    "podman-quadlets:delete", "podman-quadlets:start", "podman-quadlets:stop", "podman-quadlets:restart",
    "podman-secrets:list", "podman-secrets:read", "podman-secrets:create", "podman-secrets:update",
    "podman-secrets:delete", "podman-kube:read", "podman-kube:create", "podman-kube:delete", "gitops:list",
    "gitops:read", "gitops:create", "gitops:update", "gitops:delete", "gitops:sync", "gitops:lifecycle",
    "gitops:backup", "gitops:bidirectional", "webhooks:list", "webhooks:create", "webhooks:update",
    "webhooks:delete", "jobs:list", "jobs:read", "jobs:update", "jobs:run", "jobs:restart", "jobs:retry",
    "jobs:cancel", "jobs:ack", "notifications:list", "notifications:read", "notifications:update",
    "notifications:delete", "notifications:test", "system:read", "system:prune", "system:upgrade",
    "image-updates:list", "image-updates:read", "image-updates:check", "image-updates:apply",
    "vulnerabilities:list", "vulnerabilities:read", "vulnerabilities:scan", "vulnerabilities:update",
    "build-workspaces:list", "build-workspaces:read", "build-workspaces:create", "build-workspaces:delete",
    "activities:list", "activities:read", "activities:cancel", "activities:delete",
    "environment-settings:read", "environment-settings:update"
]'::jsonb))
    GROUP BY api_key_id
    HAVING COUNT(DISTINCT permission) = jsonb_array_length('[
    "users:list", "users:read", "users:create", "users:update", "users:delete", "roles:list", "roles:read",
    "groups:list", "groups:read",
    "apikeys:list", "apikeys:read", "apikeys:create", "apikeys:update", "apikeys:delete", "federated:list",
    "federated:read", "federated:create", "federated:update", "federated:delete", "settings:read",
    "settings:update", "environments:list", "environments:read", "environments:create",
    "environments:update", "environments:delete", "environments:pair", "environments:sync",
    "environments:restart", "registries:list", "registries:read", "registries:create", "registries:update",
    "registries:delete", "registries:test", "registries:browse", "registries:delete-tags", "templates:list",
    "templates:read", "templates:create", "templates:update", "templates:delete", "variables:list",
    "variables:read", "variables:create", "variables:update", "variables:delete", "variables:sync",
    "git-repositories:list", "git-repositories:read", "git-repositories:create", "git-repositories:update",
    "git-repositories:delete", "git-repositories:test", "git-repositories:sync", "s3-destinations:list",
    "s3-destinations:read", "s3-destinations:create", "s3-destinations:update", "s3-destinations:delete",
    "s3-destinations:test", "s3-destinations:sync", "system-backups:list", "system-backups:read",
    "system-backups:create", "system-backups:update", "system-backups:delete", "system-backups:upload",
    "system-backups:restore", "system-backups:recovery-key", "events:list", "events:delete",
    "diagnostics:read", "diagnostics:profile", "containers:list", "containers:read", "containers:logs",
    "containers:create", "containers:start", "containers:stop", "containers:restart", "containers:redeploy",
    "containers:update", "containers:kill", "containers:pause", "containers:delete", "containers:exec",
    "containers:autoupdate", "projects:list", "projects:read", "projects:logs", "projects:create",
    "projects:update", "projects:deploy", "projects:jobs:run", "projects:backup", "projects:restore",
    "projects:down", "projects:restart", "projects:delete",
    "projects:archive", "projects:export", "images:list", "images:read", "images:pull", "images:push", "images:build",
    "images:tag", "images:commit", "images:prune", "images:delete", "images:upload", "images:patch",
    "volumes:list", "volumes:read", "volumes:create", "volumes:rename", "volumes:delete", "volumes:prune",
    "volumes:upload", "volumes:backup", "networks:list", "networks:read", "networks:create",
    "networks:delete", "networks:prune", "networks:connect", "networks:disconnect", "swarm:read",
    "swarm:update", "swarm:init", "swarm:join", "swarm:leave", "swarm:unlock", "swarm-services:list",
    "swarm-services:read", "swarm-services:create", "swarm-services:update", "swarm-services:delete",
    "swarm-services:logs", "swarm-stacks:list", "swarm-stacks:read", "swarm-stacks:create",
    "swarm-stacks:update", "swarm-stacks:delete", "swarm-nodes:list", "swarm-nodes:read",
    "swarm-nodes:update", "swarm-nodes:delete", "swarm-nodes:promote", "swarm-nodes:demote",
    "swarm-configs:list", "swarm-configs:read", "swarm-configs:create", "swarm-configs:update",
    "swarm-configs:delete", "swarm-secrets:list", "swarm-secrets:read", "swarm-secrets:create",
    "swarm-secrets:update", "swarm-secrets:delete", "podman:read", "podman:autoupdate", "podman-pods:list",
    "podman-pods:read", "podman-pods:create", "podman-pods:delete", "podman-pods:prune", "podman-pods:start",
    "podman-pods:stop", "podman-pods:restart", "podman-pods:pause", "podman-pods:kill",
    "podman-quadlets:list", "podman-quadlets:read", "podman-quadlets:create", "podman-quadlets:update",
    "podman-quadlets:delete", "podman-quadlets:start", "podman-quadlets:stop", "podman-quadlets:restart",
    "podman-secrets:list", "podman-secrets:read", "podman-secrets:create", "podman-secrets:update",
    "podman-secrets:delete", "podman-kube:read", "podman-kube:create", "podman-kube:delete", "gitops:list",
    "gitops:read", "gitops:create", "gitops:update", "gitops:delete", "gitops:sync", "gitops:lifecycle",
    "gitops:backup", "gitops:bidirectional", "webhooks:list", "webhooks:create", "webhooks:update",
    "webhooks:delete", "jobs:list", "jobs:read", "jobs:update", "jobs:run", "jobs:restart", "jobs:retry",
    "jobs:cancel", "jobs:ack", "notifications:list", "notifications:read", "notifications:update",
    "notifications:delete", "notifications:test", "system:read", "system:prune", "system:upgrade",
    "image-updates:list", "image-updates:read", "image-updates:check", "image-updates:apply",
    "vulnerabilities:list", "vulnerabilities:read", "vulnerabilities:scan", "vulnerabilities:update",
    "build-workspaces:list", "build-workspaces:read", "build-workspaces:create", "build-workspaces:delete",
    "activities:list", "activities:read", "activities:cancel", "activities:delete",
    "environment-settings:read", "environment-settings:update"
]'::jsonb)
) AS admins
CROSS JOIN jsonb_array_elements_text('[
    "variables:providers:list", "variables:providers:read", "variables:providers:create",
    "variables:providers:update", "variables:providers:delete", "variables:providers:refresh"
]'::jsonb) AS granted
WHERE NOT EXISTS (
    SELECT 1 FROM api_key_permissions AS existing
    WHERE existing.api_key_id = admins.api_key_id
        AND existing.permission = granted
        AND COALESCE(existing.environment_id, '') = ''
);

-- +goose Down
DROP TABLE IF EXISTS provider_environments;
DROP TABLE IF EXISTS providers;
DELETE FROM webhooks WHERE target_type = 'provider';
UPDATE roles
SET permissions = (
    SELECT COALESCE(jsonb_agg(value), '[]'::jsonb)
    FROM jsonb_array_elements_text(roles.permissions) AS value
    WHERE value NOT LIKE 'variables:providers:%'
)
WHERE EXISTS (SELECT 1 FROM jsonb_array_elements_text(roles.permissions) AS value WHERE value LIKE 'variables:providers:%');
DELETE FROM api_key_permissions WHERE permission LIKE 'variables:providers:%';
