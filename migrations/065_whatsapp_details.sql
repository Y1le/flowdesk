ALTER TABLE wa_people
 ADD COLUMN note text NOT NULL DEFAULT '',
 ADD COLUMN updated_at timestamptz;
UPDATE wa_people SET updated_at=greatest(created_at,last_at);
ALTER TABLE wa_people ALTER COLUMN updated_at SET DEFAULT now(), ALTER COLUMN updated_at SET NOT NULL;

-- Bot bookkeeping also updates wa_people for pending messages. Only a profile
-- revision or confirmed activity changes the timestamp shown to customers.
CREATE FUNCTION wa_profile_updated() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 NEW.updated_at=clock_timestamp();
 RETURN NEW;
END $$;
CREATE TRIGGER wa_profile_updated BEFORE UPDATE OF version,last_at ON wa_people
 FOR EACH ROW WHEN (OLD.version<>NEW.version OR OLD.last_at IS DISTINCT FROM NEW.last_at)
 EXECUTE FUNCTION wa_profile_updated();
