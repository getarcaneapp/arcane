-- +goose Up
CREATE TABLE providers (
    id TEXT PRIMARY KEY,
    created_at DATETIME NOT NULL,
    updated_at DATETIME,
    name TEXT NOT NULL,
    kind TEXT NOT NULL,
    preset_id TEXT NOT NULL DEFAULT '',
    definition TEXT NOT NULL,
    inputs TEXT NOT NULL DEFAULT '{}',
    credentials TEXT NOT NULL DEFAULT '',
    path TEXT NOT NULL DEFAULT '',
    key_prefix TEXT NOT NULL DEFAULT '',
    all_environments BOOLEAN NOT NULL DEFAULT TRUE,
    inject_into_containers BOOLEAN NOT NULL DEFAULT FALSE,
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    last_fetched_at DATETIME,
    last_error TEXT NOT NULL DEFAULT '',
    last_keys TEXT NOT NULL DEFAULT '[]',
    last_key_count INTEGER NOT NULL DEFAULT 0,
    last_skipped_key_count INTEGER NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX idx_providers_name ON providers (name);
CREATE TABLE provider_environments (
    provider_id TEXT NOT NULL REFERENCES providers(id) ON DELETE CASCADE,
    environment_id TEXT NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
    PRIMARY KEY (provider_id, environment_id)
);
CREATE INDEX idx_provider_environments_env ON provider_environments (environment_id);
UPDATE roles
SET permissions = (
    SELECT json_group_array(value) FROM (
        SELECT value FROM json_each(roles.permissions)
        UNION
        SELECT value FROM json_each('[
    "variables:providers:list", "variables:providers:read", "variables:providers:create",
    "variables:providers:update", "variables:providers:delete", "variables:providers:refresh"
]')
    )
)
WHERE NOT EXISTS (
    SELECT 1 FROM json_each('[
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
]') AS prior
    WHERE prior.value NOT IN (SELECT value FROM json_each(roles.permissions))
);
INSERT INTO api_key_permissions (id, api_key_id, permission, environment_id, created_at)
SELECT
    lower(hex(randomblob(4)) || '-' || hex(randomblob(2)) || '-4' || substr(hex(randomblob(2)), 2) || '-' ||
        substr('89ab', 1 + (abs(random()) % 4), 1) || substr(hex(randomblob(2)), 2) || '-' || hex(randomblob(6))),
    admins.api_key_id,
    granted.value,
    admins.environment_id,
    CURRENT_TIMESTAMP
FROM (
    SELECT api_key_id, MIN(environment_id) AS environment_id
    FROM api_key_permissions
    WHERE COALESCE(environment_id, '') = ''
        AND permission IN (SELECT value FROM json_each('[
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
]'))
    GROUP BY api_key_id
    HAVING COUNT(DISTINCT permission) = (SELECT COUNT(*) FROM json_each('[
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
]'))
) AS admins
CROSS JOIN json_each('[
    "variables:providers:list", "variables:providers:read", "variables:providers:create",
    "variables:providers:update", "variables:providers:delete", "variables:providers:refresh"
]') AS granted
WHERE NOT EXISTS (
    SELECT 1 FROM api_key_permissions AS existing
    WHERE existing.api_key_id = admins.api_key_id
        AND existing.permission = granted.value
        AND COALESCE(existing.environment_id, '') = ''
);

-- +goose Down
DROP TABLE provider_environments;
DROP TABLE providers;
DELETE FROM webhooks WHERE target_type = 'provider';
UPDATE roles
SET permissions = (
    SELECT json_group_array(value) FROM json_each(roles.permissions) WHERE value NOT LIKE 'variables:providers:%'
)
WHERE EXISTS (SELECT 1 FROM json_each(roles.permissions) WHERE value LIKE 'variables:providers:%');
DELETE FROM api_key_permissions WHERE permission LIKE 'variables:providers:%';
