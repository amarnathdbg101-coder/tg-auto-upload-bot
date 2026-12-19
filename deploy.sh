#!/bin/bash
set -e

echo "🚀 Deploying Telegram Bulk Uploader Backend on VPS..."

# Install ffmpeg and ufw if missing
if command -v apt-get &> /dev/null; then
    apt-get update && apt-get install -y ffmpeg ufw
    ufw allow 8090/tcp || true
elif command -v yum &> /dev/null; then
    yum install -y ffmpeg
fi

# Build Go binary
echo "📦 Building Go binary..."
go build -o server ./cmd/server

# Copy systemd service
if [ -d "/etc/systemd/system" ]; then
    echo "⚙️ Setting up systemd service..."
    cp telegram-uploader.service /etc/systemd/system/
    systemctl daemon-reload
    systemctl enable telegram-uploader
    systemctl restart telegram-uploader
    echo "✅ Service started! Check status with: systemctl status telegram-uploader"
fi

echo "🎉 Deployment complete! Go Engine is listening on 0.0.0.0:8090."
