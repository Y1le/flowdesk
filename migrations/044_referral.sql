CREATE TABLE referral_links (
 project_id text PRIMARY KEY REFERENCES projects ON DELETE CASCADE,
 code text NOT NULL UNIQUE,
 version integer NOT NULL DEFAULT 1,
 enabled boolean NOT NULL
);
CREATE TABLE referral_attributions (
 project_id text PRIMARY KEY REFERENCES projects,
 sponsor_id text NOT NULL REFERENCES projects,
 alias text NOT NULL UNIQUE,
 consent_by text NOT NULL REFERENCES users,
 consent_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 link_version integer NOT NULL,
 CHECK(project_id<>sponsor_id)
);
CREATE INDEX referral_attribution_report ON referral_attributions(sponsor_id,consent_at DESC);
