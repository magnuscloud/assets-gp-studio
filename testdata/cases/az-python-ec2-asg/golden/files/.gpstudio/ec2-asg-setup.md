
# EC2 Auto Scaling setup for report-worker

**Bake (CI account).** After each candidate upload, `.gpstudio/deploy/ami-bake.sh`
starts one temporary instance from the base AMI (`resolve:ssm:/aws/service/ami-amazon-linux-latest/al2023-ami-kernel-default-x86_64`)
in `GPSTUDIO_BAKE_SUBNET`, with no key pair and no inbound rule. Through SSM Run
Command it installs the package as `.gpstudio/deploy/ec2-install.sh` does for in-place
deploys (download with the instance's role, SHA-256 check, unpack to
`/opt/report-worker/releases/<sha256>`, `/opt/report-worker/current` link) and enables the systemd unit
`report-worker`. Then it stops the instance, images it into an AMI encrypted with
`GPSTUDIO_AMI_KMS_KEY`, and terminates it. The AMI and its snapshot are tagged
`gpstudio:project`, `gpstudio:package-sha256` and `gpstudio:commit`; a package already baked is
reused.

**Deploy.** `.gpstudio/deploy/asg-deploy.sh` adds a version of the environment's launch
template with the AMI and starts an instance refresh of its Auto Scaling
group: at least 90% stays healthy, and a failed refresh rolls back.
DEV gets every baked candidate. After it passes, CI shares the AMI with
`GPSTUDIO_AMI_SHARE_ACCOUNTS` and signs `ami.json` (AMI, region, package SHA-256)
beside the release package; CD verifies both signatures, and that `ami.json`
names the package, before INT and PROD.

GP Studio creates no network, roles, keys, launch templates or groups, and it
never deregisters an AMI: your infrastructure code owns them, as follows.

## 1. Base AMI

It needs:

- the **SSM agent** (Amazon Linux and the Ubuntu AMIs ship it);
- the **AWS CLI**, `python3` and systemd (Amazon Linux 2023 has all three);
- Python 3.13 (the package holds its dependencies, built for it).;
- the service user and the systemd unit `report-worker` (section 3).

Build it with your own image pipeline, or start from Amazon Linux 2023 and
put the runtime and unit in place with user data in the launch template.

## 2. Resources

In the CI account:

- `GPSTUDIO_BAKE_SUBNET`: a private subnet with outbound HTTPS to SSM and S3 (a NAT
  gateway, or VPC endpoints for `ssm`, `ssmmessages`, `ec2messages` and S3);
  the bake uses the VPC's default security group, which needs no inbound rule;
- `GPSTUDIO_BAKE_INSTANCE_PROFILE`: `AmazonSSMManagedInstanceCore` and `s3:GetObject`
  on `arn:aws:s3:::<candidate bucket>/report-worker/*` only;
- `GPSTUDIO_AMI_KMS_KEY`: a customer-managed key whose key policy lets the CI role use it
  for EBS (`kms:ViaService` `ec2.us-east-2.amazonaws.com`) and lets the later
  accounts use it, so their groups can launch the shared AMIs;
- a Data Lifecycle Manager policy that deregisters old AMIs with the tag
  `gpstudio:project=report-worker`, keeping those still in use.

In each environment's account:

| Environment | Launch template and group | AMIs from |
|---|---|---|
| DEV | `GPSTUDIO_LAUNCH_TEMPLATE`, `GPSTUDIO_ASG_NAME` | the bake (candidate) |
| INT | `GPSTUDIO_LAUNCH_TEMPLATE`, `GPSTUDIO_ASG_NAME` | shared after DEV passed (release) |
| PROD | `GPSTUDIO_LAUNCH_TEMPLATE`, `GPSTUDIO_ASG_NAME` | shared after DEV passed (release) |

- The group uses the launch template, with load balancer health checks and a
  default instance warmup, so a refresh only counts instances that serve.
- In the later accounts, a KMS grant on the AMI key for the
  `AWSServiceRoleForAutoScaling` role (`kms:CreateGrant` from that account,
  once), or Auto Scaling cannot launch the encrypted AMI.

## 3. The service

A user without a login shell runs the service; the release files stay owned by
root, so the service cannot change its own code. An example unit, to install
as `/etc/systemd/system/report-worker.service` (adjust the command and the
environment to your app):

```ini
[Unit]
Description=report-worker
After=network-online.target
Wants=network-online.target

[Service]
User=report-worker
Group=report-worker
WorkingDirectory=/opt/report-worker/current
Environment=PYTHONPATH=/opt/report-worker/current
ExecStart=/usr/bin/python3 app.py
Restart=on-failure
RestartSec=5
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
ReadOnlyPaths=/opt/report-worker
StateDirectory=report-worker

[Install]
WantedBy=multi-user.target
```

Create the user (`useradd --system --no-create-home --shell /usr/sbin/nologin report-worker`)
and install the unit in the base AMI. The bake enables it; instances start it
at boot.

## 4. Rollback

A failed refresh rolls back by itself. To go back later, run CD by hand with an
earlier release package (see `.gpstudio/NEXT_STEPS.md`): CD verifies its `ami.json`
and refreshes the group to that AMI, as long as the AMI still exists.
