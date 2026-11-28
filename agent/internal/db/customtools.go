package db

// CustomTool is a user-defined installable: any tech the built-in catalog
// doesn't cover, with the commands to detect and install it.
type CustomTool struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	CheckCmd   string `json:"checkCmd"`
	InstallCmd string `json:"installCmd"`
}

func (d *DB) CreateCustomTool(t *CustomTool) error {
	_, err := d.Exec(`INSERT INTO custom_tools (id, name, check_cmd, install_cmd) VALUES (?,?,?,?)`,
		t.ID, t.Name, t.CheckCmd, t.InstallCmd)
	return err
}

func (d *DB) ListCustomTools() ([]CustomTool, error) {
	rows, err := d.Query(`SELECT id, name, check_cmd, install_cmd FROM custom_tools ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []CustomTool{}
	for rows.Next() {
		var t CustomTool
		if err := rows.Scan(&t.ID, &t.Name, &t.CheckCmd, &t.InstallCmd); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (d *DB) GetCustomTool(id string) (*CustomTool, error) {
	var t CustomTool
	err := d.QueryRow(`SELECT id, name, check_cmd, install_cmd FROM custom_tools WHERE id = ?`, id).
		Scan(&t.ID, &t.Name, &t.CheckCmd, &t.InstallCmd)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

func (d *DB) DeleteCustomTool(id string) error {
	_, err := d.Exec(`DELETE FROM custom_tools WHERE id = ?`, id)
	return err
}
