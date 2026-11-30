package config

import (
	"fmt"
	"net"
	"strconv"
	"strings"
)

// validateMetricsAddr checks the host:port shape and port range. The host is
// left to net.Listen, whose failure at startup is logged and nonfatal.
func validateMetricsAddr(addr string) (string, error) {
	addr = strings.TrimSpace(addr)
	if strings.EqualFold(addr, "off") {
		return "off", nil
	}
	if _, port, err := net.SplitHostPort(addr); err != nil {
		return "", fmt.Errorf("METRICS_ADDR must be host:port or off")
	} else if _, err := strconv.ParseUint(port, 10, 16); err != nil {
		return "", fmt.Errorf("METRICS_ADDR port must be numeric (0-65535)")
	}
	return addr, nil
}
