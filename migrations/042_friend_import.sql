CREATE TABLE friend_batches (
 project_id text NOT NULL REFERENCES projects(id),
 id text NOT NULL,
 actor_id text NOT NULL REFERENCES users(id),
 digest text NOT NULL,
 authorized boolean NOT NULL CHECK(authorized),
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY (project_id,id),
 UNIQUE (project_id,digest)
);
CREATE INDEX friend_batch_history ON friend_batches(project_id,created_at DESC,id DESC);

CREATE TABLE friend_exclusions (
 project_id text NOT NULL REFERENCES projects(id),
 phone text NOT NULL CHECK(phone ~ '^[+][1-9][0-9]{6,14}$'),
 actor_id text NOT NULL REFERENCES users(id),
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY (project_id,phone)
);

CREATE TABLE friend_rows (
 project_id text NOT NULL,
 batch_id text NOT NULL,
 line int NOT NULL CHECK(line>1),
 phone text NOT NULL CHECK(phone='' OR phone ~ '^[+][1-9][0-9]{6,14}$'),
 status text NOT NULL CHECK(status IN ('columns','phone','duplicate','excluded','waiting','unknown','failed','added')),
 account_id text,
 receipt text,
 failure text CHECK(failure IN ('permission','unreachable','rejected','limit')),
 updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY (project_id,batch_id,line),
 FOREIGN KEY (project_id,batch_id) REFERENCES friend_batches(project_id,id),
 CHECK ((status IN ('columns','phone')) = (phone='')),
 CHECK ((status IN ('unknown','failed','added')) = (account_id IS NOT NULL)),
 CHECK ((status IN ('failed','added')) = (receipt IS NOT NULL)),
 CHECK ((status='failed') = (failure IS NOT NULL))
);
CREATE UNIQUE INDEX friend_once ON friend_rows(project_id,phone) WHERE status IN ('waiting','unknown','failed','added');
