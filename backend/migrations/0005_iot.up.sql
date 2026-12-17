-- 0005 V2.0 IoT：设备、电表读数、峰谷电价、告警与告警状态
BEGIN;
-- 冷间告警参数：超出设定区间 tolerance ℃ 且持续 sustain 分钟才告警（过滤开门瞬时温升）
ALTER TABLE base_cold_room ADD COLUMN alarm_tolerance_c NUMERIC(4, 1) NOT NULL DEFAULT 1.0 CHECK (alarm_tolerance_c >= 0);
ALTER TABLE base_cold_room ADD COLUMN alarm_sustain_min INT NOT NULL DEFAULT 15 CHECK (alarm_sustain_min BETWEEN 1 AND 240);
ALTER TABLE base_cold_room ADD COLUMN door_alarm_min INT NOT NULL DEFAULT 10 CHECK (door_alarm_min BETWEEN 1 AND 240);

CREATE TABLE iot_device (
    id              BIGSERIAL PRIMARY KEY,
    device_code     VARCHAR(64) NOT NULL UNIQUE,
    device_name     VARCHAR(64) NOT NULL,
    device_type     VARCHAR(16) NOT NULL CHECK (device_type IN ('SENSOR', 'METER')),  -- SENSOR=温湿度+门磁；METER=智能电表
    room_id         BIGINT REFERENCES base_cold_room(id),   -- METER 为空 = 共用制冷主机总表
    token_sha256    CHAR(64) NOT NULL,
    status          SMALLINT NOT NULL DEFAULT 1,
    last_seen_at    TIMESTAMPTZ,
    offline_after_min INT NOT NULL DEFAULT 10 CHECK (offline_after_min BETWEEN 2 AND 1440),  -- 超过该分钟无新读数判离线（探头 10、电表 35）
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (device_type = 'METER' OR room_id IS NOT NULL)
);
-- 一个冷间只能有一块启用的独立电表、一个总表
CREATE UNIQUE INDEX uq_meter_room ON iot_device(COALESCE(room_id, 0)) WHERE device_type = 'METER' AND status = 1;

-- 边缘采集端重传幂等：同一冷间同一时刻只保留一条
CREATE UNIQUE INDEX uq_telemetry_room_time ON iot_room_telemetry(room_id, collected_at);

-- 智能电表累计读数（与 iot_room_telemetry 分开：总表不属于任何冷间，且无温度）
CREATE TABLE iot_meter_reading (
    device_id       BIGINT NOT NULL REFERENCES iot_device(id),
    collected_at    TIMESTAMPTZ NOT NULL,
    kwh_total       NUMERIC(14, 3) NOT NULL CHECK (kwh_total >= 0),
    PRIMARY KEY (device_id, collected_at)
);

-- 峰谷分时电价：按园区本地小时 [hour_start, hour_end)
CREATE TABLE fin_elec_tariff (
    hour_start  SMALLINT NOT NULL CHECK (hour_start BETWEEN 0 AND 23),
    hour_end    SMALLINT NOT NULL CHECK (hour_end BETWEEN 1 AND 24 AND hour_end > hour_start),
    band        VARCHAR(8) NOT NULL CHECK (band IN ('PEAK', 'FLAT', 'VALLEY')),
    price       NUMERIC(8, 4) NOT NULL CHECK (price > 0),
    PRIMARY KEY (hour_start)
);
INSERT INTO fin_elec_tariff VALUES
 (0, 6, 'VALLEY', 0.3600), (6, 8, 'FLAT', 0.7400), (8, 11, 'PEAK', 1.1200), (11, 18, 'FLAT', 0.7400),
 (18, 21, 'PEAK', 1.1200), (21, 22, 'FLAT', 0.7400), (22, 24, 'VALLEY', 0.3600);

-- 日电费来源：METER=电表读数自动生成；MANUAL=手工录入电费单（优先，自动生成不覆盖）
ALTER TABLE fin_daily_electricity ADD COLUMN source VARCHAR(8) NOT NULL DEFAULT 'MANUAL';
ALTER TABLE fin_daily_electricity ADD COLUMN meter_resets INT NOT NULL DEFAULT 0;

CREATE TABLE iot_alarm (
    id              BIGSERIAL PRIMARY KEY,
    room_id         BIGINT REFERENCES base_cold_room(id),
    device_id       BIGINT REFERENCES iot_device(id),
    alarm_type      VARCHAR(16) NOT NULL CHECK (alarm_type IN ('OVER_TEMP', 'UNDER_TEMP', 'DOOR_OPEN', 'OFFLINE')),
    started_at      TIMESTAMPTZ NOT NULL,
    ended_at        TIMESTAMPTZ,
    threshold_c     NUMERIC(5, 2),
    peak_value      NUMERIC(6, 2),        -- 超温为最高温、低温为最低温、门磁/离线为持续分钟
    acked_by        BIGINT REFERENCES sys_user(id),
    acked_at        TIMESTAMPTZ,
    ack_note        VARCHAR(255),
    notified_at     TIMESTAMPTZ,
    CHECK (ended_at IS NULL OR ended_at >= started_at)
);
-- 同一冷间同一类型同时只能有一条进行中的告警（离线按设备）
CREATE UNIQUE INDEX uq_alarm_active ON iot_alarm(COALESCE(room_id, 0), alarm_type, COALESCE(device_id, 0)) WHERE ended_at IS NULL;
CREATE INDEX idx_alarm_started ON iot_alarm(started_at DESC);

-- 告警状态机持久化（每冷间一行）
CREATE TABLE iot_room_state (
    room_id      BIGINT PRIMARY KEY REFERENCES base_cold_room(id),
    last_at      TIMESTAMPTZ NOT NULL,
    over_since   TIMESTAMPTZ,
    under_since  TIMESTAMPTZ,
    door_since   TIMESTAMPTZ
);
COMMIT;
