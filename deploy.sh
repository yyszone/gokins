
#!/usr/bin/env bash
set -Eeuo pipefail

APP_DIR=/root/gokins-app
ENV_DIR=/etc/gokins
SERVICE=/etc/systemd/system/gokins.service

[[ $EUID -eq 0 ]] || { echo "请使用 root 执行"; exit 1; }
: "${GOKINS_BASE_URL:?请设置 GOKINS_BASE_URL}"
: "${GOKINS_API_URL:?请设置 GOKINS_API_URL}"

GOKINS_BASE_URL="${GOKINS_BASE_URL%/}"
GOKINS_API_URL="${GOKINS_API_URL%/}"

case "$(uname -m)" in
  x86_64)  PLATFORM=linux-amd64 ;;
  aarch64) PLATFORM=linux-arm64 ;;
  armv7l|armv7*) PLATFORM=linux-arm ;;
  *) echo "不支持的架构：$(uname -m)"; exit 1 ;;
esac

command -v curl >/dev/null
command -v python3 >/dev/null
command -v systemctl >/dev/null

mkdir -p "$APP_DIR" "$ENV_DIR"
chmod 700 "$ENV_DIR"

if [[ -e "$APP_DIR/gokins" && "${FORCE_INSTALL:-0}" != 1 ]]; then
  echo "已存在 $APP_DIR/gokins，拒绝覆盖。确认要覆盖时设置 FORCE_INSTALL=1"
  exit 1
fi

TMP="$(mktemp -d "$APP_DIR/.install.XXXXXX")"
trap 'rm -rf "$TMP"' EXIT

BASE="$GOKINS_BASE_URL/$PLATFORM"

echo "下载平台：$PLATFORM"
curl -fsSL "$BASE/manifest.json" -o "$TMP/manifest.json"

FILE="$(python3 - "$TMP/manifest.json" "$PLATFORM" <<'PY'
import json, sys
m = json.load(open(sys.argv[1], encoding="utf-8"))
platform = sys.argv[2]
expected = "gokins-" + platform + ".zip"

assert m.get("schema_version") == 2, "manifest schema 不支持"
assert m.get("platform") == platform, "平台不匹配"
assert m.get("file") == expected, "压缩包文件名不匹配"
assert m.get("binary") == "gokins", "二进制文件名不匹配"
assert len(m.get("archive_sha256", "")) == 64, "archive SHA256 无效"
assert len(m.get("binary_sha256", "")) == 64, "binary SHA256 无效"
assert 0 < int(m.get("archive_size", 0)) < 512 * 1024 * 1024
assert 0 < int(m.get("binary_size", 0)) < 256 * 1024 * 1024
print(expected)
PY
)"

curl -fL --retry 3 "$BASE/$FILE" -o "$TMP/package.zip"

python3 - "$TMP/manifest.json" "$TMP/package.zip" "$TMP/gokins" <<'PY'
import hashlib, json, os, sys, zipfile

manifest, archive, output = sys.argv[1:]
m = json.load(open(manifest, encoding="utf-8"))

def sha256(path):
    h = hashlib.sha256()
    with open(path, "rb") as f:
        for block in iter(lambda: f.read(1024 * 1024), b""):
            h.update(block)
    return h.hexdigest()

assert os.path.getsize(archive) == int(m["archive_size"]), "压缩包大小不匹配"
assert sha256(archive) == m["archive_sha256"], "压缩包 SHA256 不匹配"

with zipfile.ZipFile(archive) as z:
    names = [i for i in z.infolist() if not i.is_dir()]
    assert len(names) == 1 and names[0].filename == "gokins", "ZIP 内容不符合预期"
    info = names[0]
    assert info.file_size == int(m["binary_size"]), "二进制大小不匹配"
    data = z.read(info)
    import hashlib
    assert hashlib.sha256(data).hexdigest() == m["binary_sha256"], "二进制 SHA256 不匹配"
    with open(output, "wb") as f:
        f.write(data)

os.chmod(output, 0o755)
print("manifest、压缩包、二进制校验通过")
PY

# 保留已有数据目录，不清理 queue.json 或其他业务文件。
install -m 0755 "$TMP/gokins" "$APP_DIR/gokins.new"
mv -f "$APP_DIR/gokins.new" "$APP_DIR/gokins"

TOKEN="$(openssl rand -hex 32)"
cat > "$ENV_DIR/gokins.env" <<EOF
GOKINS_BASE_URL=$GOKINS_BASE_URL
GOKINS_API_URL=$GOKINS_API_URL
GOKINS_UPDATE_TOKEN=$TOKEN
EOF
chmod 600 "$ENV_DIR/gokins.env"

cat > "$SERVICE" <<'EOF'
[Unit]
Description=Gokins
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=root
WorkingDirectory=/root/gokins-app
EnvironmentFile=/etc/gokins/gokins.env
ExecStart=/root/gokins-app/gokins
Restart=on-failure
RestartSec=3
TimeoutStopSec=15min
KillMode=control-group
LimitNOFILE=65535

[Install]
WantedBy=multi-user.target
EOF

systemctl daemon-reload
systemctl enable gokins
systemctl restart gokins

echo "等待 Gokins 启动..."
for i in $(seq 1 45); do
  if curl -fsS "$GOKINS_API_URL/healthz" >/dev/null; then
    echo "Gokins 首次部署成功：$APP_DIR/gokins"
    exit 0
  fi
  sleep 2
done

echo "启动后健康检查失败，请检查：journalctl -u gokins -n 100"
exit 1

