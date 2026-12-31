-- +goose Up
-- Migration 135 was the last change to the permission catalog.
UPDATE roles
SET permissions = (
    SELECT json_group_array(value) FROM (
        SELECT value FROM json_each(roles.permissions)
        UNION SELECT value FROM json_each('["plugins:list","plugins:read","plugins:execute"]')
    )
)
WHERE NOT EXISTS (
    SELECT value FROM json_each('[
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
]')
    UNION ALL SELECT value FROM json_each('[
    "variables:providers:list", "variables:providers:read", "variables:providers:create",
    "variables:providers:update", "variables:providers:delete", "variables:providers:refresh"
]')
    EXCEPT SELECT value FROM json_each(roles.permissions)
);

-- Grant only Plugin User to split-role admins. Changing a shared partial role would affect other users.
-- Role names are unique, so a custom role already using the name moves aside with its grants and members.
-- It keeps the new name on rollback, because a name alone cannot show which roles this migration changed.
UPDATE roles SET name = 'Plugin User (' || id || ')' WHERE name = 'Plugin User' AND id <> 'role_plugin_user';

INSERT INTO roles (id, name, description, permissions, built_in)
VALUES ('role_plugin_user', 'Plugin User', 'List, open and run environment plugins', '["plugins:list","plugins:read","plugins:execute"]', TRUE)
ON CONFLICT (id) DO NOTHING;

WITH global_roles AS (
    SELECT user_id, role_id FROM user_role_assignments WHERE environment_id IS NULL
    UNION
    SELECT gm.user_id, gra.role_id FROM group_members gm
    JOIN group_role_assignments gra ON gra.group_id = gm.group_id
    WHERE gra.environment_id IS NULL
), grants AS (
    SELECT g.user_id, json_group_array(p.value) AS permissions
    FROM global_roles g
    JOIN roles r ON r.id = g.role_id
    CROSS JOIN json_each(r.permissions) p
    GROUP BY g.user_id
)
INSERT INTO user_role_assignments (id, user_id, role_id)
SELECT lower(hex(randomblob(4)) || '-' || hex(randomblob(2)) || '-4' || substr(hex(randomblob(2)), 2) || '-' ||
        substr('89ab', 1 + (abs(random()) % 4), 1) || substr(hex(randomblob(2)), 2) || '-' || hex(randomblob(6))), user_id, 'role_plugin_user'
FROM grants
WHERE NOT EXISTS (
    SELECT value FROM json_each('[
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
]')
    UNION ALL SELECT value FROM json_each('[
    "variables:providers:list", "variables:providers:read", "variables:providers:create",
    "variables:providers:update", "variables:providers:delete", "variables:providers:refresh"
]')
    EXCEPT SELECT value FROM json_each(grants.permissions)
) AND EXISTS (
    SELECT value FROM json_each('["plugins:list","plugins:read","plugins:execute"]')
    EXCEPT SELECT value FROM json_each(grants.permissions)
);

INSERT INTO api_key_permissions (id, api_key_id, permission, environment_id, created_at)
SELECT
    lower(hex(randomblob(4)) || '-' || hex(randomblob(2)) || '-4' || substr(hex(randomblob(2)), 2) || '-' ||
        substr('89ab', 1 + (abs(random()) % 4), 1) || substr(hex(randomblob(2)), 2) || '-' || hex(randomblob(6))),
    admins.api_key_id, granted.value, admins.environment_id, CURRENT_TIMESTAMP
FROM (
    SELECT api_key_id, MIN(environment_id) AS environment_id
    FROM api_key_permissions
    WHERE COALESCE(environment_id, '') = '' AND permission IN (SELECT value FROM json_each('[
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
]')
    UNION ALL SELECT value FROM json_each('[
    "variables:providers:list", "variables:providers:read", "variables:providers:create",
    "variables:providers:update", "variables:providers:delete", "variables:providers:refresh"
]'))
    GROUP BY api_key_id
    HAVING COUNT(DISTINCT permission) = (SELECT COUNT(*) FROM (SELECT value FROM json_each('[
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
]')
    UNION ALL SELECT value FROM json_each('[
    "variables:providers:list", "variables:providers:read", "variables:providers:create",
    "variables:providers:update", "variables:providers:delete", "variables:providers:refresh"
]')))
) AS admins
CROSS JOIN json_each('["plugins:list","plugins:read","plugins:execute"]') AS granted
WHERE NOT EXISTS (
    SELECT 1 FROM api_key_permissions AS existing
    WHERE existing.api_key_id = admins.api_key_id AND existing.permission = granted.value
        AND COALESCE(existing.environment_id, '') = ''
);

-- +goose Down
DELETE FROM user_role_assignments WHERE role_id = 'role_plugin_user';
DELETE FROM roles WHERE id = 'role_plugin_user' AND built_in;

UPDATE roles
SET permissions = (
    SELECT json_group_array(value) FROM json_each(roles.permissions) WHERE value NOT LIKE 'plugins:%'
)
WHERE EXISTS (SELECT 1 FROM json_each(roles.permissions) WHERE value LIKE 'plugins:%');
DELETE FROM api_key_permissions WHERE permission LIKE 'plugins:%';
