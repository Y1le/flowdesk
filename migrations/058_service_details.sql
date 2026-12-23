ALTER TABLE crm_items
    ADD COLUMN paid_minor bigint NOT NULL DEFAULT 0 CHECK (paid_minor BETWEEN 0 AND amount_minor),
    ADD COLUMN image_id text NOT NULL DEFAULT '',
    ADD CHECK (kind='orders' OR image_id='');

-- Historical orders recorded payment in full. Refunds retain the original receipt.
UPDATE crm_items SET paid_minor=amount_minor
 WHERE kind='orders' AND status IN ('paid','fulfilled','refunded');

-- Hook replacement revokes approval. Changing a client version also requires fresh consent.
CREATE TABLE crm_conversion_grants (
    client_id text NOT NULL,
    label text NOT NULL,
    destination text NOT NULL,
    client_version integer NOT NULL,
    authorized boolean NOT NULL,
    version integer NOT NULL DEFAULT 1,
    changed_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY(client_id,label),
    FOREIGN KEY(client_id,label) REFERENCES open_hooks(client_id,label) ON DELETE CASCADE
);
