-- Keep the version after uninstall so a queued job can never reuse a grant.
CREATE TABLE app_store_installs (
    project_id text NOT NULL REFERENCES projects ON DELETE CASCADE,
    app_id text NOT NULL,
    version integer NOT NULL CHECK (version > 0),
    state text NOT NULL CHECK (state IN ('absent', 'disabled', 'enabled')),
    installed_by text REFERENCES users,
    installed_at timestamptz,
    target text NOT NULL DEFAULT '',
    credential_ref text NOT NULL DEFAULT '',
    model_version integer NOT NULL DEFAULT 0 CHECK (model_version >= 0),
    grants jsonb NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(grants) = 'array'),
    checks bigint NOT NULL DEFAULT 0,
    last_check text NOT NULL DEFAULT '',
    checked_at timestamptz,
    PRIMARY KEY (project_id, app_id),
    CHECK ((state = 'absent') = (installed_by IS NULL)),
    CHECK ((state = 'absent') = (installed_at IS NULL)),
    CHECK (state <> 'absent' OR (credential_ref = '' AND model_version = 0 AND target = '' AND grants = '[]')),
    CHECK (state <> 'enabled' OR (target <> '' AND grants <> '[]' AND (credential_ref <> '' OR model_version > 0)))
);

CREATE TABLE app_store_usage (
    project_id text NOT NULL,
    app_id text NOT NULL,
    request_id text NOT NULL,
    version integer NOT NULL,
    scope text NOT NULL,
    units bigint NOT NULL CHECK (units >= 0),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (project_id, app_id, request_id),
    FOREIGN KEY (project_id, app_id) REFERENCES app_store_installs ON DELETE CASCADE
);
