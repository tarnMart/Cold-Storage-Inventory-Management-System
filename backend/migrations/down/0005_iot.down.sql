DROP TABLE IF EXISTS iot_room_state, iot_alarm, fin_elec_tariff, iot_meter_reading, iot_device;
DROP INDEX IF EXISTS uq_telemetry_room_time;
ALTER TABLE fin_daily_electricity DROP COLUMN IF EXISTS source, DROP COLUMN IF EXISTS meter_resets;
ALTER TABLE base_cold_room DROP COLUMN IF EXISTS alarm_tolerance_c, DROP COLUMN IF EXISTS alarm_sustain_min, DROP COLUMN IF EXISTS door_alarm_min;
