
# EC2 setup for portal-web

Each deploy sends `.gpstudio/deploy/ec2-install.sh` through SSM Run Command to
the running instances that carry the environment's tag
(`GPSTUDIO_EC2_TARGET_TAG`, `key=value`), one instance at a time. On each
instance it downloads the package from S3 with the instance's own role,
checks its SHA-256, unpacks it to `/srv/portal/releases/<sha256>`, points
`/srv/portal/current` at it and restarts the systemd unit `portal`. If the
service does not stay up, that instance goes back to its previous release
and the rollout stops. The last three releases stay on disk.

GP Studio creates no instances, roles or units: your infrastructure code
does, as follows.

## 1. Instances

| Environment | Tag (`GPSTUDIO_EC2_TARGET_TAG`) | Reads packages from |
|---|---|---|
| DEV | e.g. `app=portal-web-dev` | the bucket in GPSTUDIO_CANDIDATE_BUCKET (candidate) |
| INT | e.g. `app=portal-web-int` | the bucket in GPSTUDIO_RELEASE_BUCKET (release) |
| PROD | e.g. `app=portal-web-prod` | the bucket in GPSTUDIO_RELEASE_BUCKET (release) |

Every instance needs:

- the **SSM agent**, running and registered (Amazon Linux and the Ubuntu AMIs
  ship it), and the `AmazonSSMManagedInstanceCore` policy on its instance
  profile;
- in its instance profile, `s3:GetObject` on
  `arn:aws:s3:::<bucket>/portal-web/*` for the bucket in the table (see
  `.gpstudio/aws-permissions.md`); nothing else from this pipeline;
- the **AWS CLI**, `python3` and systemd (Amazon Linux 2023 has all three);
- Node.js 24.

Tag only the instances of one environment with its value: every running
instance with the tag gets the release.

## 2. The service

A user without a login shell runs the service; the release files stay owned by
root, so the service cannot change its own code. An example unit, to install
as `/etc/systemd/system/portal.service` (adjust the command and the
environment to your app):

```ini
[Unit]
Description=portal-web
After=network-online.target
Wants=network-online.target

[Service]
User=portal-web
Group=portal-web
WorkingDirectory=/srv/portal/current
Environment=NODE_ENV=production
ExecStart=/usr/bin/node /srv/portal/current/server.js
Restart=on-failure
RestartSec=5
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
ReadOnlyPaths=/srv/portal
StateDirectory=portal-web

[Install]
WantedBy=multi-user.target
```

Create the user (`useradd --system --no-create-home --shell /usr/sbin/nologin portal-web`),
then `systemctl daemon-reload` and `systemctl enable portal`. The first deploy
creates `/srv/portal` and starts the service.

## 3. Rollback

Run CD by hand with an earlier release package (see `.gpstudio/NEXT_STEPS.md`).
If it is one of the last three, the instances switch back without a download.
