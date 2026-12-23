UPDATE digest_schedule SET weekday=1,local_time='09:00',changed_at=now(),version=version+1
WHERE weekday<>1 OR local_time<>time '09:00';
ALTER TABLE digest_schedule ADD CONSTRAINT digest_fixed_time CHECK(weekday=1 AND local_time=time '09:00');
