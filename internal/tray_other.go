//go:build !darwin && !windows

package internal

func RunSystemTray(sm *ServerManager) {
	select {}
}

func PickSystemPathsAny() ([]string, bool, error) {
	return nil, true, nil
}
