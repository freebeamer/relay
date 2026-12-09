-- Connection logs a paired phone publishes for review. upload_id is
-- chosen by the phone so a retried upload is stored once.
CREATE TABLE IF NOT EXISTS device_logs (
    client_id TEXT NOT NULL REFERENCES clients(id),
    upload_id TEXT NOT NULL,
    reason TEXT NOT NULL,
    app_version TEXT NOT NULL,
    created_at TIMESTAMP NOT NULL,
    received_at TIMESTAMP NOT NULL,
    size INTEGER NOT NULL,
    body TEXT NOT NULL,
    PRIMARY KEY (client_id, upload_id)
);

CREATE INDEX IF NOT EXISTS idx_device_logs_received ON device_logs(received_at);

PRAGMA user_version = 4;
