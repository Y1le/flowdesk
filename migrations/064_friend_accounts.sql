ALTER TABLE friend_batches
 ADD COLUMN account_id text,
 ADD COLUMN account_version integer,
 ADD FOREIGN KEY (project_id,account_id) REFERENCES channel_accounts(project_id,id),
 ADD CHECK ((account_id IS NULL) = (account_version IS NULL) AND account_version > 0);

ALTER TABLE friend_rows DROP CONSTRAINT friend_rows_line_check,
 ADD CHECK (line >= 1);
