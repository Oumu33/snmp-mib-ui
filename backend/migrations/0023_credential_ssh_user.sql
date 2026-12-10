-- 0023：凭据档案补 ssh_user 列（契约 BACKEND-CONTRACT-20261124 §1）。
-- ssh_password 类档案自带登录用户（主机绑定后 SSH 通道用户以档案为准）；
-- 其余类型可空。存量行 NULL 不受影响。
ALTER TABLE credentials ADD COLUMN ssh_user TEXT;
