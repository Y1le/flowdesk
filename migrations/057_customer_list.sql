-- Removing a customer from the directory keeps the source record and its history.
ALTER TABLE chat_contacts ADD COLUMN customer_deleted_at timestamptz;
ALTER TABLE wa_people ADD COLUMN customer_deleted_at timestamptz;

CREATE TABLE customer_groups (
 project_id text NOT NULL REFERENCES projects ON DELETE CASCADE,
 id text NOT NULL,
 name text NOT NULL CHECK(char_length(name) BETWEEN 1 AND 64),
 version integer NOT NULL DEFAULT 1,
 PRIMARY KEY(project_id,id)
);
CREATE UNIQUE INDEX customer_group_name ON customer_groups(project_id, lower(name));

-- A provider group belongs to one account. New arrivals inherit the same grouping.
CREATE TABLE customer_group_links (
 project_id text NOT NULL,
 account_id text NOT NULL,
 source_group text NOT NULL CHECK(source_group<>''),
 group_id text NOT NULL,
 PRIMARY KEY(project_id,account_id,source_group),
 FOREIGN KEY(project_id,account_id) REFERENCES channel_accounts ON DELETE CASCADE,
 FOREIGN KEY(project_id,group_id) REFERENCES customer_groups ON DELETE CASCADE
);
CREATE INDEX customer_group_members ON customer_group_links(project_id,group_id);
