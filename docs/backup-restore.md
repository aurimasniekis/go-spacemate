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

The files people add are in the database, so every backup holds all of them and
is larger by as much. Plan for the limit under Settings, Files, times the number
of backups you keep. When files are removed, the database uses their space again
but does not get smaller; a new backup does.

Before an update changes the database, SpaceMate also copies it to
`<data dir>/snapshots`. It keeps up to three such copies for each set of
migrations, and each holds all files. Plan room on the disk for them too.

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
