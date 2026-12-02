package cli

import (
	"os"
	"strconv"
	"strings"
	"syscall"
)

// dieWithServer makes the worker of a service outside the sandbox end when
// the server does (spec 064 R9). Its children do not.
func dieWithServer(attr *syscall.SysProcAttr) {
	attr.Pdeathsig = syscall.SIGKILL
}

// treeExists reports whether a live process of the group the worker pid led
// is left. A zombie is not live: it has ended, and in a container without
// an init nothing may ever reap it. When /proc cannot be read, the group
// counts as long as the kernel knows it.
func treeExists(pid int) bool {
	members, err := liveGroupMembers(pid)
	if err != nil {
		return processExists(-pid)
	}
	return len(members) > 0
}

// liveGroupMembers lists the processes of group pgid that are not zombies,
// from /proc.
func liveGroupMembers(pgid int) ([]int, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	var pids []int
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		stat, err := os.ReadFile("/proc/" + e.Name() + "/stat")
		if err != nil {
			continue
		}
		// The fields after the command, which is in parentheses and may
		// hold spaces: state, ppid, pgrp.
		rest := strings.Fields(string(stat[strings.LastIndexByte(string(stat), ')')+1:]))
		if len(rest) < 3 || rest[0] == "Z" {
			continue
		}
		if g, _ := strconv.Atoi(rest[2]); g == pgid {
			pids = append(pids, pid)
		}
	}
	return pids, nil
}
