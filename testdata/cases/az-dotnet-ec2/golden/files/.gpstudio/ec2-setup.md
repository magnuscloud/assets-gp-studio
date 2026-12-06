
# EC2 setup for claims-api

Each deploy sends `.gpstudio/deploy/ec2-install.sh` through SSM Run Command to
the running instances that carry the environment's tag
(`GPSTUDIO_EC2_TARGET_TAG`, `key=value`), one instance at a time. On each
instance it downloads the package from S3 with the instance's own role,
checks its SHA-256, unpacks it to `/opt/claims-api/releases/<sha256>`, points
`/opt/claims-api/current` at it and restarts the systemd unit `claims-api`. If the
service does not stay up, that instance goes back to its previous release
and the rollout stops. The last three releases stay on disk.

GP Studio creates no instances, roles or units: your infrastructure code
does, as follows.

## 1. Instances

| Environment | Tag (`GPSTUDIO_EC2_TARGET_TAG`) | Reads packages from |
|---|---|---|
| DEV | e.g. `app=claims-api-dev` | example-claims-candidate (candidate) |
| INT | e.g. `app=claims-api-int` | example-claims-release (release) |
| PROD | e.g. `app=claims-api-prod` | example-claims-release (release) |

Every instance needs:

- the **SSM agent**, running and registered (Amazon Linux and the Ubuntu AMIs
  ship it), and the `AmazonSSMManagedInstanceCore` policy on its instance
  profile;
- in its instance profile, `s3:GetObject` on
  `arn:aws:s3:::<bucket>/claims-api/*` for the bucket in the table (see
  `.gpstudio/aws-permissions.md`); nothing else from this pipeline;
- the **AWS CLI**, `python3` and systemd (Amazon Linux 2023 has all three);
- the ASP.NET Core runtime 10.0.

Tag only the instances of one environment with its value: every running
instance with the tag gets the release.

## 2. The service

A user without a login shell runs the service; the release files stay owned by
root, so the service cannot change its own code. An example unit, to install
as `/etc/systemd/system/claims-api.service` (adjust the command and the
environment to your app):

```ini
[Unit]
Description=claims-api
After=network-online.target
Wants=network-online.target

[Service]
User=claims-api
Group=claims-api
WorkingDirectory=/opt/claims-api/current
Environment=DOTNET_CLI_TELEMETRY_OPTOUT=1
ExecStart=/usr/bin/dotnet /opt/claims-api/current/Claims.Api.dll
Restart=on-failure
RestartSec=5
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
ReadOnlyPaths=/opt/claims-api
StateDirectory=claims-api

[Install]
WantedBy=multi-user.target
```

Create the user (`useradd --system --no-create-home --shell /usr/sbin/nologin claims-api`),
then `systemctl daemon-reload` and `systemctl enable claims-api`. The first deploy
creates `/opt/claims-api` and starts the service.

## 3. Rollback

Run CD by hand with an earlier release package (see `.gpstudio/NEXT_STEPS.md`).
If it is one of the last three, the instances switch back without a download.
