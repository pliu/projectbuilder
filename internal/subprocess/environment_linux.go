package subprocess

import (
	"os"
	"strconv"
)

func processEnvironment(pid int) []byte {
	env, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/environ")
	if err != nil {
		return nil
	}
	return env
}
