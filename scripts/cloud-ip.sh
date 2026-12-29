#!/usr/bin/env bash
# Prints this server's public IPv4 address when it is a cloud server that hides
# it behind a private one (AWS, Google Cloud, Azure); prints nothing otherwise.
# Only asks the provider's own metadata address, which never leaves its network.
ask() { curl -fsS --noproxy '*' --connect-timeout 1 --max-time 2 "$@" 2>/dev/null; }
is_ip() { [[ "$1" =~ ^([0-9]{1,3}\.){3}[0-9]{1,3}$ ]]; }
meta=http://169.254.169.254

aws() {
  local token
  token=$(ask -X PUT "$meta/latest/api/token" -H 'X-aws-ec2-metadata-token-ttl-seconds: 60') || return 1
  ask -H "X-aws-ec2-metadata-token: $token" "$meta/latest/meta-data/public-ipv4"
}
gcp() {
  ask -H 'Metadata-Flavor: Google' "$meta/computeMetadata/v1/instance/network-interfaces/0/access-configs/0/external-ip"
}
azure() {
  ask -H 'Metadata: true' "$meta/metadata/instance/network/interface/0/ipv4/ipAddress/0/publicIpAddress?api-version=2021-02-01&format=text"
}

for cloud in aws gcp azure; do
  ip=$($cloud) && is_ip "$ip" && { echo "$ip"; break; }
done
exit 0
