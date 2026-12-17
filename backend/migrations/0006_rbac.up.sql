-- 0006 可配置角色与权限（RBAC）：内置 4 个角色及默认权限与 V1 固定角色一致
BEGIN;
CREATE TABLE sys_role (
    code         VARCHAR(24) PRIMARY KEY CHECK (code ~ '^[A-Z][A-Z0-9_]{1,23}$'),
    name         VARCHAR(32) NOT NULL UNIQUE,
    description  VARCHAR(255),
    is_builtin   BOOLEAN NOT NULL DEFAULT FALSE,   -- 内置角色不可删除
    is_admin     BOOLEAN NOT NULL DEFAULT FALSE,   -- 管理员：隐式全部权限，不可修改
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE TABLE sys_role_permission (
    role_code  VARCHAR(24) NOT NULL REFERENCES sys_role(code) ON DELETE CASCADE ON UPDATE CASCADE,
    perm_code  VARCHAR(48) NOT NULL,
    PRIMARY KEY (role_code, perm_code)
);
INSERT INTO sys_role (code, name, description, is_builtin, is_admin) VALUES
 ('BOSS', '老板', '超级管理员：全部权限，不可修改', TRUE, TRUE),
 ('FINANCE', '财务', '驾驶舱、对账单与收款、计费合同、净利与风控报表', TRUE, FALSE),
 ('DOCK_CLERK', '磅房文员', '月台入库 / 出库 / 期初赋码 / 库内作业', TRUE, FALSE),
 ('KEEPER', '库管员', '库存台账、移库、盘点、温控告警处置', TRUE, FALSE);
INSERT INTO sys_role_permission (role_code, perm_code)
SELECT 'FINANCE', unnest(ARRAY['dashboard.view','inventory.view','audit.view','iot.view','profit.view','billing.view','billing.issue','billing.receive','master.owner'])
UNION ALL SELECT 'DOCK_CLERK', unnest(ARRAY['dashboard.view','inbound.receive','inbound.init','outbound.allocate','outbound.ship','outbound.cancel','inventory.view','inventory.move','inventory.adjust','iot.view'])
UNION ALL SELECT 'KEEPER', unnest(ARRAY['dashboard.view','inventory.view','inventory.move','inventory.adjust','iot.view','iot.ack']);

-- 已有用户的角色必须是存在的角色（未知角色如 OWNER_PORTAL 预留值不应出现在库里）
ALTER TABLE sys_user ADD CONSTRAINT fk_user_role FOREIGN KEY (role) REFERENCES sys_role(code) ON UPDATE CASCADE;

-- 超温收货授权人留痕
ALTER TABLE inv_batch ADD COLUMN temp_override_by BIGINT REFERENCES sys_user(id);
COMMIT;
