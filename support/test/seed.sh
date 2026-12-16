B=http://localhost:18095; J=$(dirname $0)/jar; H='X-Requested-With: support'
curl -s -c $J -H "$H" -d '{"password":"ui-test-password-1"}' $B/admin/api/login >/dev/null
key() { curl -s -b $J -H "$H" -d "{\"customer\":\"$1\"}" $B/admin/api/licences | python3 -c 'import sys,json;print(json.load(sys.stdin)["key"])'; }
rep() { # key id cpu mem disk checkstatus
  curl -s -o /dev/null -H "Authorization: Bearer $1" -d "{\"install_id\":\"$2\",\"platform_version\":\"1.0.0\",\"machine\":{\"cpu_pct\":$3,\"mem_pct\":$4,\"disk_pct\":$5,\"disk_free_gb\":8,\"load1\":0.4,\"uptime_secs\":86400},\"checks\":[{\"name\":\"Disk space\",\"status\":\"$6\",\"detail\":\"d\"}],\"modules\":[{\"id\":\"wiki\",\"version\":\"1\",\"status\":\"running\"}],\"logs\":[]}" $B/api/report; }
K1=$(key "Acme Dental"); K2=$(key "Birch Law"); K3=$(key "Cedar Co")
for i in 1 2 3 4 5; do rep $K1 aaaaaaaa-0000-0000-0000-000000000001 $((10+i*5)) $((40+i)) 50 ok; sleep 1; done
rep $K2 bbbbbbbb-0000-0000-0000-000000000002 95 92 91 bad
rep $K3 cccccccc-0000-0000-0000-000000000003 20 30 40 ok
echo "$K1" > $(dirname $0)/k1
