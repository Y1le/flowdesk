ALTER TABLE knowledge_questions
 ADD COLUMN staff_id text NOT NULL DEFAULT '',
 ADD COLUMN staff_name text NOT NULL DEFAULT '',
 ADD COLUMN discovered_at timestamptz,
 ADD COLUMN review_id text;

UPDATE knowledge_questions SET discovered_at=updated_at WHERE status='pending';
UPDATE knowledge_questions k SET discovered_at=a.created_at
 FROM audit a WHERE a.project_id=k.project_id AND a.action='question.submit' AND a.detail=k.id AND k.status<>'pending';
UPDATE knowledge_questions SET review_id=id WHERE status<>'pending';
ALTER TABLE knowledge_questions ALTER COLUMN discovered_at SET DEFAULT clock_timestamp();
CREATE INDEX knowledge_pending_group ON knowledge_questions(project_id,library,staff_id,lower(title))
 WHERE status='pending';
