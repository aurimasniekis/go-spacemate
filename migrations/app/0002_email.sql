-- The address of an account, in lower case. An administrator sets it, or the
-- single sign-on vouches for it: whoever could set their own could take over
-- the chat account of somebody else.
ALTER TABLE users ADD COLUMN email TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX users_email ON users (email) WHERE email <> '';

-- Somebody separated this identity from its account. Its address does not link
-- it again; a code does.
ALTER TABLE external_identities ADD COLUMN separated INTEGER NOT NULL DEFAULT 0 CHECK (separated IN (0, 1));
