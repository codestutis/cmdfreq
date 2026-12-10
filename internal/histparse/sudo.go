package histparse

import "strings"

// Long options map to the corresponding short option; preserve-env optionally
// accepts an attached list, unlike the other switches.
var sudoLongOptions = map[string]byte{
	"askpass": 'A', "bell": 'B', "background": 'b',
	"close-from": 'C', "chdir": 'D', "preserve-env": 'E',
	"edit": 'e', "group": 'g', "set-home": 'H', "host": 'h',
	"login": 'i', "remove-timestamp": 'K', "reset-timestamp": 'k',
	"list": 'l', "no-update": 'N', "non-interactive": 'n',
	"preserve-groups": 'P', "prompt": 'p', "chroot": 'R',
	"stdin": 'S', "shell": 's', "other-user": 'U',
	"command-timeout": 'T', "user": 'u', "version": 'V', "validate": 'v',
}

func unwrapSudo(args []string) []string {
	for len(args) > 0 && args[0] == "sudo" {
		args = sudoCommand(args[1:])
	}
	return args
}

// sudoCommand only identifies explicit commands. Unknown or incomplete syntax
// is skipped so an option's value cannot accidentally become a command.
func sudoCommand(args []string) []string {
	for len(args) > 0 {
		arg := args[0]
		if !strings.HasPrefix(arg, "-") && !isAssignment(arg) {
			return args
		}
		args = args[1:]
		if arg == "--" {
			return commandArgs(args)
		}
		if isAssignment(arg) {
			continue
		}
		if arg == "-" {
			return nil
		}

		options := arg[1:]
		value, attached := "", false
		long := strings.HasPrefix(arg, "--")
		if long {
			name, v, ok := strings.Cut(arg[2:], "=")
			option, known := sudoLongOptions[name]
			if !known {
				return nil
			}
			options, value, attached = string(option), v, ok
		}
		for i := 0; i < len(options); i++ {
			option := options[i]
			switch {
			case strings.ContainsRune("elKvV", rune(option)):
				return nil // Edit, list, and maintenance actions do not run the operand.
			case strings.ContainsRune("CDghpRTuU", rune(option)):
				if !long && i+1 < len(options) {
					value, attached = options[i+1:], true
				}
				if !attached {
					if len(args) == 0 {
						return nil
					}
					value, args = args[0], args[1:]
				}
				if value == "" {
					return nil
				}
				// A value consumes the rest of a short option cluster.
				i = len(options)
			case strings.ContainsRune("ABbEHikNnPSs", rune(option)):
				if attached && (option != 'E' || value == "") {
					return nil
				}
			default:
				return nil
			}
		}
	}
	return nil
}
