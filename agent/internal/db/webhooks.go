package db

import "time"

// WebhookDelivery is one call the git host made to an app's webhook, kept so the
// console can show what arrived and what was done about it ("GitHub says it
// delivered, but nothing deployed").
type WebhookDelivery struct {
	ID       int64  `json:"id"`
	AppID    string `json:"appId"`
	At       string `json:"at"`
	Event    string `json:"event"`    // push, ping, ...
	Result   string `json:"result"`   // deployed | queued | ignored | rejected
	Detail   string `json:"detail"`   // why, in words
	Delivery string `json:"delivery"` // the git host's delivery id
	Remote   string `json:"remote"`   // who sent it
}

const keepDeliveries = 30

func (d *DB) migrateWebhooks() error {
	_, err := d.Exec(`
	CREATE TABLE IF NOT EXISTS webhook_deliveries (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		app_id TEXT NOT NULL,
		at TEXT NOT NULL,
		event TEXT NOT NULL DEFAULT '',
		result TEXT NOT NULL,
		detail TEXT NOT NULL DEFAULT '',
		delivery TEXT NOT NULL DEFAULT '',
		remote TEXT NOT NULL DEFAULT ''
	);
	CREATE INDEX IF NOT EXISTS webhook_deliveries_app ON webhook_deliveries (app_id, id);`)
	return err
}

// AddWebhookDelivery records a delivery and keeps only the newest ones per app.
func (d *DB) AddWebhookDelivery(w WebhookDelivery) error {
	if w.At == "" {
		w.At = time.Now().UTC().Format(time.RFC3339)
	}
	if _, err := d.Exec(`INSERT INTO webhook_deliveries (app_id, at, event, result, detail, delivery, remote) VALUES (?,?,?,?,?,?,?)`,
		w.AppID, w.At, clip(w.Event, 40), w.Result, clip(w.Detail, 300), clip(w.Delivery, 80), clip(w.Remote, 80)); err != nil {
		return err
	}
	_, err := d.Exec(`DELETE FROM webhook_deliveries WHERE app_id = ? AND id NOT IN
		(SELECT id FROM webhook_deliveries WHERE app_id = ? ORDER BY id DESC LIMIT ?)`, w.AppID, w.AppID, keepDeliveries)
	return err
}

// ListWebhookDeliveries returns an app's recent deliveries, newest first.
func (d *DB) ListWebhookDeliveries(appID string) ([]WebhookDelivery, error) {
	rows, err := d.Query(`SELECT id, app_id, at, event, result, detail, delivery, remote FROM webhook_deliveries WHERE app_id = ? ORDER BY id DESC LIMIT ?`, appID, keepDeliveries)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WebhookDelivery{}
	for rows.Next() {
		var w WebhookDelivery
		if err := rows.Scan(&w.ID, &w.AppID, &w.At, &w.Event, &w.Result, &w.Detail, &w.Delivery, &w.Remote); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

func clip(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
