package main

import (
	"bufio"
	"fmt"
	"io"
	"strings"
)

func uiHeading(out io.Writer, title string) {
	fmt.Fprintln(out)
	fmt.Fprintln(out, strings.Repeat("=", 48))
	fmt.Fprintln(out, "NETBRIDGE PRO")
	fmt.Fprintln(out, "=== "+title+" ===")
	fmt.Fprintln(out, strings.Repeat("=", 48))
}

func uiPairingReady(out io.Writer, d deploymentRequest, key string) {
	uiHeading(out, "PAIRING READY / SERVER")
	fmt.Fprintln(out, "Role:", formatTunnelRole("server", d.TunnelName))
	fmt.Fprintln(out, "[PASS] Background enrollment ready")
	fmt.Fprintln(out, "=== 01 / SERVER INFORMATION ===")
	fmt.Fprintf(out, "Server address      : %s\nTunnel port         : %d\n", d.ServerIP, d.TunnelPort)
	if len(d.ClientPorts) > 0 {
		fmt.Fprintf(out, "Public ports        : %s\n", formatMultiPorts(d.ClientPorts))
		fmt.Fprintf(out, "Client target ports : %s\n", formatMultiPorts(d.ClientPorts))
		fmt.Fprintf(out, "Total mappings      : %d\n", len(d.ClientPorts))
	} else {
		fmt.Fprintf(out, "Public port         : %d\nClient target port  : %d\n", d.PublicPort, d.TargetPort)
		fmt.Fprintln(out, "Total mappings      : 1")
	}
	fmt.Fprintln(out, "Transport           : TCP-TLS / MUX")
	fmt.Fprintln(out, "\n=== 02 / SECURE PAIRING KEY ===")
	fmt.Fprintln(out, "[INFO] Copy the entire key below. Private, one use, 10-minute lifetime.")
	fmt.Fprintln(out)
	fmt.Fprintln(out, "=== SECURE PAIRING KEY =========================")
	fmt.Fprintln(out)
	fmt.Fprintln(out, key)
	fmt.Fprintln(out)
	fmt.Fprintln(out, "=== END OF KEY =================================")
	fmt.Fprintln(out)
	fmt.Fprintln(out, "=== 03 / NEXT STEP ===")
	fmt.Fprintln(out, "Open NetBridge on the client machine.")
	fmt.Fprintln(out, "Select Install as Client and paste the complete key.")
	fmt.Fprintln(out, "[WAIT] Iran tunnel activation follows foreign enrollment.")
	fmt.Fprintln(out, "You may close SSH; enrollment runs independently.")
}

func uiContinue(scanner *bufio.Scanner, out io.Writer) {
	fmt.Fprintln(out)
	fmt.Fprintln(out, strings.Repeat("=", 48))
	fmt.Fprint(out, "Press ENTER to return to main menu: ")
	scanner.Scan()
	rc35MainReturn = true
	fmt.Fprintln(out)
}
