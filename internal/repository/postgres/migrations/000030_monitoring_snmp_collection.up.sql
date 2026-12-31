-- Additive monitoring & SNMP collection columns for Milestone 1 (#437).
ALTER TABLE interfaces ADD COLUMN IF NOT EXISTS if_type INTEGER NOT NULL DEFAULT 0;

ALTER TABLE devices ADD COLUMN IF NOT EXISTS dynamic_interfaces_enabled BOOLEAN;
ALTER TABLE devices ADD COLUMN IF NOT EXISTS dynamic_interface_regex TEXT NOT NULL DEFAULT '';
ALTER TABLE devices ADD COLUMN IF NOT EXISTS max_interface_series INTEGER NOT NULL DEFAULT 0;

ALTER TABLE snmp_profiles ADD COLUMN IF NOT EXISTS dynamic_interfaces_enabled BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE snmp_profiles ADD COLUMN IF NOT EXISTS dynamic_interface_regex TEXT NOT NULL DEFAULT '';
ALTER TABLE snmp_profiles ADD COLUMN IF NOT EXISTS max_interface_series INTEGER NOT NULL DEFAULT 0;
