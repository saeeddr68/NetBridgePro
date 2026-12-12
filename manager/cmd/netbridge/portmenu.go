package main

import (
	"bufio"
	"fmt"
	"io"
)

type portInventoryReader func() (
	managedPortInventory, error,
)

var nativePortInventory portInventoryReader = func() (
	managedPortInventory, error,
) {
	return managedPortInventory{},
		fmt.Errorf("port management requires Linux")
}

func portManagementMenu(
	scanner *bufio.Scanner,
	out io.Writer,
	read portInventoryReader,
) {
	if read == nil {
		fmt.Fprintln(out, "Port inventory unavailable.")
		return
	}

	for {
		fmt.Fprintln(out, "\n========== MANAGE PORTS ==========")
		fmt.Fprintln(out, "01. List Ports")
		fmt.Fprintln(out, "00. Back")
		fmt.Fprint(out, "Select an option: ")

		if !scanner.Scan() {
			return
		}

		choice := normalize(scanner.Text())

		if len(choice) == 1 {
			choice = "0" + choice
		}

		switch choice {
		case "00":
			return

		case "01":
			inventory, err := read()

			if err != nil {
				fmt.Fprintln(out, "Unable to read ports:", err)
				continue
			}

			printManagedPorts(out, inventory)

		default:
			fmt.Fprintln(out, "Invalid option.")
		}
	}
}
