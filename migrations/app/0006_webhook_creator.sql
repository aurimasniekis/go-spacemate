-- Who added a webhook, so that the person can still be named, and their webhooks
-- listed when their account is disabled or deleted. The name is kept for after a
-- deletion. Empty: unknown.
ALTER TABLE webhooks ADD COLUMN created_by_id TEXT NOT NULL DEFAULT '';
ALTER TABLE webhooks ADD COLUMN created_by_name TEXT NOT NULL DEFAULT '';

-- Those from before are known as far as the audit log still tells.
UPDATE webhooks SET (created_by_id, created_by_name) = (
    SELECT a.actor_id, coalesce((SELECT coalesce(nullif(u.display_name, ''), u.username) FROM users u WHERE u.id = a.actor_id), a.actor_name)
    FROM audit_events a
    WHERE a.target_kind = 'webhook' AND a.target_id = webhooks.id AND a.action = 'webhook.create' AND a.actor_kind = 'user'
    ORDER BY a.seq LIMIT 1)
WHERE EXISTS (SELECT 1 FROM audit_events a
    WHERE a.target_kind = 'webhook' AND a.target_id = webhooks.id AND a.action = 'webhook.create' AND a.actor_kind = 'user');
