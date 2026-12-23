# The old name stays where stored data depends on it

The app was renamed from remote-agent to Sprintmind on a server that was already in use. Everything a person reads or types took the new name, but the live server keeps the old one for its data folder (`/var/lib/remote-agent`), its secrets folder (`/var/lib/secrets/remote-agent`) and its host name, which is the web address. The app also keeps the old name in what its stored data depends on and nobody sees: the database file, the hidden marks by which it finds its own GitHub comments, and its private git refs. `nix/hosts/droplet.nix` and the code keep these on purpose, so they are not leftovers to tidy up.

## Considered Options

- Move the folders once, during the update. Rejected: the server installs every merge by itself, so the live database would be moved with nobody watching. A rollback would then start the old version on an empty folder, and agents could not resume their sessions, which are stored under the path they ran in.
- Change the host name. Rejected for now: to a browser, a new address is a different app, so every device would lose its sign-in, its home-screen app and its notifications, and old links would stop working.
- Write new marks in GitHub comments and recognise both. Rejected: nobody sees the marks, and after a rollback the old version would not find the new ones and would post its comments a second time.

## Consequences

- A new server gets the new name: `/var/lib/sprintmind` is the default data folder, and only a server that was set up before the rename sets another one.
- The service's system user was renamed too. The live server gives it the id of the old user, so the update changes no file's owner. A rollback creates the old user with a new id, and systemd then changes the owner of the whole data folder once.
