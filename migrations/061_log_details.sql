ALTER TABLE audit
 ADD COLUMN request_pattern text,
 ADD COLUMN request_network cidr CHECK (
   (family(request_network)=4 AND masklen(request_network)=24) OR
   (family(request_network)=6 AND masklen(request_network)=48)
 );
