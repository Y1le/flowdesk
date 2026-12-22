ALTER TABLE ai_settings ADD COLUMN provider text NOT NULL DEFAULT 'compatible'
    CHECK (provider IN ('compatible','openai','deepseek'));
ALTER TABLE ai_probes ADD COLUMN provider text NOT NULL DEFAULT 'compatible'
    CHECK (provider IN ('compatible','openai','deepseek'));
