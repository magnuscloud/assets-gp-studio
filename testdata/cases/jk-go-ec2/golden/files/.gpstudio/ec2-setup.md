
# EC2 setup for tiles-svc

Each deploy sends `.gpstudio/deploy/ec2-install.sh` through SSM Run Command to
the running instances that carry the environment's tag
(`GPSTUDIO_EC2_TARGET_TAG`, `key=value`), one instance at a time. On each
instance it downloads the package from S3 with the instance's own role,
checks its SHA-256, unpacks it to `/opt/tiles-svc/releases/<sha256>`, points
`/opt/tiles-svc/current` at it and restarts the systemd unit `tiles-svc`. If the
service does not stay up, that instance goes back to its previous release
and the rollout stops. The last three releases stay on disk.

GP Studio creates no instances, roles or units: your infrastructure code
does, as follows.

## 1. Instances

| Environment | Tag (`GPSTUDIO_EC2_TARGET_TAG`) | Reads packages from |
|---|---|---|
| DEV | e.g. `app=tiles-svc-dev` | example-tiles-candidate (candidate) |
| QA | e.g. `app=tiles-svc-qa` | example-tiles-release (release) |
| UAT | e.g. `app=tiles-svc-uat` | example-tiles-release (release) |
| PROD | e.g. `app=tiles-svc-prod` | example-tiles-release (release) |

Every instance needs:

- the **SSM agent**, running and registered (Amazon Linux and the Ubuntu AMIs
  ship it), and the `AmazonSSMManagedInstanceCore` policy on its instance
  profile;
- in its instance profile, `s3:GetObject` on
  `arn:aws:s3:::<bucket>/tiles-svc/*` for the bucket in the table (see
  `.gpstudio/aws-permissions.md`); nothing else from this pipeline;
- the **AWS CLI**, `python3` and systemd (Amazon Linux 2023 has all three);
- no language runtime: the Go binary is static.

Tag only the instances of one environment with its value: every running
instance with the tag gets the release.

## 2. The service

A user without a login shell runs the service; the release files stay owned by
root, so the service cannot change its own code. An example unit, to install
as `/etc/systemd/system/tiles-svc.service` (adjust the command and the
environment to your app):

```ini
[Unit]
Description=tiles-svc
After=network-online.target
Wants=network-online.target

[Service]
User=tiles-svc
Group=tiles-svc
WorkingDirectory=/opt/tiles-svc/current
ExecStart=/opt/tiles-svc/current/app
Restart=on-failure
RestartSec=5
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
ReadOnlyPaths=/opt/tiles-svc
StateDirectory=tiles-svc

[Install]
WantedBy=multi-user.target
```

Create the user (`useradd --system --no-create-home --shell /usr/sbin/nologin tiles-svc`),
then `systemctl daemon-reload` and `systemctl enable tiles-svc`. The first deploy
creates `/opt/tiles-svc` and starts the service.

## 3. Rollback

Run CD by hand with an earlier release package (see `.gpstudio/NEXT_STEPS.md`).
If it is one of the last three, the instances switch back without a download.
