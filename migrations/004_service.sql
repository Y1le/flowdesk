-- Sales orders describe the merchant's sales, not purchases of platform credits.
CREATE TABLE crm_items (
    project_id text NOT NULL,
    kind text NOT NULL CHECK (kind IN ('orders','tickets')),
    id text NOT NULL,
    request_id text NOT NULL,
    conversation_id text NOT NULL,
    created_by text NOT NULL REFERENCES users(id),
    title text NOT NULL CHECK (char_length(title) BETWEEN 1 AND 180),
    note text NOT NULL DEFAULT '' CHECK (char_length(note)<=2000),
    platform text NOT NULL DEFAULT '',
    external_ref text NOT NULL DEFAULT '',
    currency text NOT NULL DEFAULT '',
    amount_minor bigint NOT NULL DEFAULT 0 CHECK (amount_minor BETWEEN 0 AND 9007199254740991),
    status text NOT NULL DEFAULT 'pending',
    version integer NOT NULL DEFAULT 1 CHECK (version>=1),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY(project_id,kind,id),
    UNIQUE(project_id,kind,created_by,request_id),
    FOREIGN KEY(project_id,conversation_id) REFERENCES chat_conversations(project_id,id),
    CHECK (CASE WHEN kind='orders' THEN
        currency ~ '^[A-Z]{3}$' AND amount_minor>0 AND status IN ('pending','paid','fulfilled','cancelled','refunded')
        ELSE currency='' AND amount_minor=0 AND platform='' AND external_ref='' AND status IN ('pending','processing','completed','closed') END)
);
CREATE INDEX crm_list ON crm_items(project_id,kind,updated_at DESC);
CREATE UNIQUE INDEX crm_external_order ON crm_items(project_id,platform,external_ref) WHERE kind='orders' AND external_ref<>'';
CREATE TABLE crm_updates (
    project_id text NOT NULL,
    kind text NOT NULL,
    item_id text NOT NULL,
    version integer NOT NULL,
    actor text NOT NULL REFERENCES users(id),
    status text NOT NULL,
    detail text NOT NULL CHECK (char_length(detail)<=2000),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY(project_id,kind,item_id,version),
    FOREIGN KEY(project_id,kind,item_id) REFERENCES crm_items(project_id,kind,id)
);
