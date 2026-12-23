-- Read-only upgrade review for #58. Run using an authorized database client.
-- Review every custom grant, including dormant roles and unassigned roles.
-- IDs identify members and grant authors without exporting credentials.
SELECT r.id AS role_id, r.code AS role_code, r.status AS role_status,
       p.code AS permission_code, p.status AS permission_status,
       rp.create_user_id AS permission_granted_by, ur.user_id AS member_id,
       ur.create_user_id AS member_added_by
FROM t_role r
LEFT JOIN t_role_permission rp ON rp.role_id = r.id
LEFT JOIN t_permission p ON p.id = rp.permission_id
LEFT JOIN t_user_role ur ON ur.role_id = r.id
WHERE r.is_system = 0 OR r.code IN ('admin', 'super_admin')
ORDER BY r.id, ur.user_id, p.code;

-- Check personal exceptions separately, including expired and denied grants.
SELECT up.user_id, p.code AS permission_code, up.effect, up.expired_at,
       up.create_user_id AS granted_by
FROM t_user_permission up
LEFT JOIN t_permission p ON p.id = up.permission_id
ORDER BY up.user_id, p.code;
