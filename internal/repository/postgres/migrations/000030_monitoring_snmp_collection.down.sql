ALTER TABLE snmp_profiles DROP COLUMN IF EXISTS max_interface_series;
ALTER TABLE snmp_profiles DROP COLUMN IF EXISTS dynamic_interface_regex;
ALTER TABLE snmp_profiles DROP COLUMN IF EXISTS dynamic_interfaces_enabled;

ALTER TABLE devices DROP COLUMN IF EXISTS max_interface_series;
ALTER TABLE devices DROP COLUMN IF EXISTS dynamic_interface_regex;
ALTER TABLE devices DROP COLUMN IF EXISTS dynamic_interfaces_enabled;

ALTER TABLE interfaces DROP COLUMN IF EXISTS if_type;
