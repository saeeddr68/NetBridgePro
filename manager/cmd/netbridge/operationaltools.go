package main

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func operationalInput(s *bufio.Scanner, out io.Writer, prompt string) (string, bool) {
	fmt.Fprint(out, prompt)
	if !s.Scan() {
		return "", false
	}
	v := strings.TrimSpace(s.Text())
	return v, v != ""
}

func connectionTestMenu(s *bufio.Scanner, out io.Writer) {
	host, ok := operationalInput(s, out, "Host or IP: ")
	if !ok {
		return
	}
	p, ok := operationalInput(s, out, "TCP port: ")
	if !ok {
		return
	}
	port, err := strconv.Atoi(p)
	if err != nil || port < 1 || port > 65535 {
		fmt.Fprintln(out, "Invalid port.")
		return
	}
	start := time.Now()
	c, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), 5*time.Second)
	if err != nil {
		fmt.Fprintln(out, "TCP connection failed:", err)
		return
	}
	c.Close()
	fmt.Fprintln(out, "TCP connection successful:", time.Since(start).Round(time.Millisecond))
	fmt.Fprintln(out, "Tunnel authentication and data transfer not verified.")
}

func networkInspection(out io.Writer, run commandRunner) {
	fmt.Fprintln(out, "Network settings (read-only):")
	for _, item := range [][2]string{{"TCP algorithm", "net.ipv4.tcp_congestion_control"}, {"Available algorithms", "net.ipv4.tcp_available_congestion_control"}, {"Queue discipline", "net.core.default_qdisc"}, {"Listen backlog", "net.core.somaxconn"}, {"Receive buffer (B)", "net.ipv4.tcp_rmem"}, {"Send buffer (B)", "net.ipv4.tcp_wmem"}} {
		serverRow(out, item[0], commandValue(run, "/usr/sbin/sysctl", "-n", item[1]))
	}
	fmt.Fprintln(out, "No network settings changed.")
}

func preparePortMenu(s *bufio.Scanner, out io.Writer, action portEditAction) {
	fmt.Fprintln(out, "Prepare coordinated offline changes; no live service will be modified.")
	iran, ok := operationalInput(s, out, "Iran config file: ")
	if !ok {
		return
	}
	foreign, ok := operationalInput(s, out, "Foreign config file: ")
	if !ok {
		return
	}
	a, err := readPrivateFile(iran, managedMaxConfigSize)
	if err != nil {
		fmt.Fprintln(out, err)
		return
	}
	defer clear(a)
	b, err := readPrivateFile(foreign, managedMaxConfigSize)
	if err != nil {
		fmt.Fprintln(out, err)
		return
	}
	defer clear(b)
	x, err := parseManagedPorts(a)
	if err != nil {
		fmt.Fprintln(out, err)
		return
	}
	y, err := parseManagedPorts(b)
	if err != nil {
		fmt.Fprintln(out, err)
		return
	}
	if err = verifyPortPair(x, y); err != nil {
		fmt.Fprintln(out, err)
		return
	}
	r := portEditRequest{Action: action}
	if action != portEditAdd {
		for i, row := range x.Rows {
			fmt.Fprintf(out, "%02d. Client port %d (Server %d)\n", i+1, row.ForeignPort, row.IranPort)
		}
		v, ok := operationalInput(s, out, "Select port (0 cancels): ")
		if !ok {
			return
		}
		i, e := strconv.Atoi(normalize(v))
		if e != nil || i < 1 || i > len(x.Rows) {
			return
		}
		row := x.Rows[i-1]
		r.Name = row.Name
		r.NodeID = row.NodeID
		r.IranPort = row.IranPort
		r.ForeignPort = row.ForeignPort
	}
	if action != portEditRemove {
		v, ok := operationalInput(s, out, "New client port: ")
		if !ok {
			return
		}
		n, e := strconv.Atoi(normalize(v))
		if e != nil || n < 1 || n > 65535 || n == x.TunnelPort {
			fmt.Fprintln(out, "Invalid or protected port.")
			return
		}
		for _, row := range x.Rows {
			if row.Name != r.Name && (row.ForeignPort == n || row.IranPort == n) {
				fmt.Fprintln(out, "Port already mapped.")
				return
			}
		}
		if action == portEditAdd {
			r.Name = fmt.Sprintf("tcp-%d", n)
			if len(x.Rows) == 0 {
				fmt.Fprintln(out, "No existing node identity; cannot add mapping.")
				return
			}
			r.NodeID = x.Rows[0].NodeID
			r.IranPort = n
			for _, row := range x.Rows {
				if row.NodeID != r.NodeID {
					fmt.Fprintln(out, "Multiple node identities; unsupported.")
					return
				}
			}
		}
		if action == portEditUpdate && r.IranPort == r.ForeignPort {
			r.IranPort = n
		}
		r.ForeignPort = n
	}
	dir, ok := operationalInput(s, out, "Existing private output directory: ")
	if !ok {
		return
	}
	fmt.Fprintf(out, "Prepare %s: %s (Server %d / Client %d)\n", action, r.Name, r.IranPort, r.ForeignPort)
	token := "PREPARE"
	if action == portEditRemove {
		token = "REMOVE"
	}
	v, ok := operationalInput(s, out, "Type "+token+" to confirm: ")
	if !ok || !strings.EqualFold(v, token) {
		return
	}
	if err := preparePortFiles(iran, foreign, dir, r); err != nil {
		fmt.Fprintln(out, "Preparation failed:", err)
		return
	}
	fmt.Fprintln(out, "Prepared both candidate files. NOT ACTIVE. Coordinated deployment required.")
}

func preparePortFiles(iran, foreign, dir string, r portEditRequest) error {
	if err := checkPrivateDir(dir); err != nil {
		return err
	}
	if err := nativeSafeParent(filepath.Join(dir, "candidate")); err != nil {
		return err
	}
	a, err := readPrivateFile(iran, managedMaxConfigSize)
	if err != nil {
		return err
	}
	defer clear(a)
	b, err := readPrivateFile(foreign, managedMaxConfigSize)
	if err != nil {
		return err
	}
	defer clear(b)
	x, y, err := prepareManagedPortPair(a, b, r)
	if err != nil {
		return err
	}
	defer clear(x)
	defer clear(y)
	return runNativeTransaction(func(tx *nativeTransaction) error {
		if err := tx.createFile(filepath.Join(dir, "iran-candidate.json"), x, 0600); err != nil {
			return err
		}
		return tx.createFile(filepath.Join(dir, "foreign-candidate.json"), y, 0600)
	})
}
