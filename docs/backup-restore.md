# Backup and restore

Two things matter: the database, and the master key that opens the secrets in
it.

## Back up

```sh
spacemate backup
```

writes a consistent copy to `<data dir>/backups` and removes old ones. It is
safe while the server runs. In the container:

```sh
docker compose exec spacemate spacemate backup
```

Copy the file to another machine. Do not copy `spacemate.db` itself while the
server runs.

Keep the master key somewhere else: `master.key` in the data directory, or what
you set as `SPACEMATE_SECRETS_MASTER_KEY`. Who has both the backup and the key
has your tokens.

## Restore

1. Stop the server.
2. Put the copy in the place of `spacemate.db`, and delete `spacemate.db-wal`
   and `spacemate.db-shm` if they are there.
3. Put `master.key` back, or set the variable.
4. Start the server.

Without the key everything but the secrets is there. Enter the tokens again.

## What an old copy does not know

Tasks that were approved after the backup may be in SpaceMan already. Look into
its inbox before you approve them again. Tasks that were waiting for
delivery in the copy are sent, with the same key as before. SpaceMan recognizes
the key for 24 hours. With an older copy, compare the two before you start the
server with a connection to SpaceMan.
