CREATE TABLE archive_imports (
 id text PRIMARY KEY,
 project_id text NOT NULL REFERENCES projects ON DELETE CASCADE,
 source text NOT NULL CHECK(source IN ('salesmartly','yingdiantong','chatwoot')),
 workspace text NOT NULL,
 client_id text NOT NULL,
 creator text NOT NULL REFERENCES users,
 chunks int NOT NULL CHECK(chunks BETWEEN 1 AND 1000),
 accepted int NOT NULL DEFAULT 0 CHECK(accepted BETWEEN 0 AND chunks),
 reverted boolean NOT NULL DEFAULT false,
 created_at timestamptz NOT NULL DEFAULT now(),
 UNIQUE(project_id,client_id),
 UNIQUE(project_id,source,workspace,id)
);
CREATE TABLE archive_chunks (
 job_id text NOT NULL REFERENCES archive_imports ON DELETE CASCADE,
 part int NOT NULL,
 digest text NOT NULL,
 report jsonb NOT NULL,
 PRIMARY KEY(job_id,part)
);
CREATE TABLE archive_customers (
 project_id text NOT NULL,
 source text NOT NULL,
 workspace text NOT NULL,
 job_id text NOT NULL,
 external_id text NOT NULL,
 payload jsonb NOT NULL,
 history_count integer NOT NULL,
 media_count integer NOT NULL,
 PRIMARY KEY(project_id,source,workspace,external_id),
 FOREIGN KEY(project_id,source,workspace,job_id) REFERENCES archive_imports(project_id,source,workspace,id) ON DELETE CASCADE
);
CREATE INDEX archive_customer_job ON archive_customers(job_id,external_id);
