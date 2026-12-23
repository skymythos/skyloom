package runtimeactivity

import (
	"bytes"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type procStat struct {
	state string
	ppid  int
}

type procTree struct {
	procs    map[int]procStat
	children map[int][]int
}

func (t *Tracker) scanProc() (int, error) {
	t.mu.Lock()
	procRoot := t.procRoot
	managedRoots := maps.Clone(t.managedRoots)
	interactiveShells := maps.Clone(t.interactiveShells)
	t.mu.Unlock()
	if procRoot == "" {
		return 0, nil
	}
	root, err := os.OpenRoot(procRoot)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, nil
		}
		return 0, err
	}
	defer func() { _ = root.Close() }()
	tree, err := readProcTree(procRoot, root, os.Getpid())
	if err != nil {
		return 0, err
	}
	return countUserProcesses(root, tree, interactiveShells, managedRoots), nil
}

func readProcTree(procRoot string, root *os.Root, selfPID int) (*procTree, error) {
	entries, err := os.ReadDir(procRoot)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return &procTree{}, nil
		}
		return nil, err
	}
	tree := &procTree{
		procs:    make(map[int]procStat, len(entries)),
		children: make(map[int][]int, len(entries)),
	}
	for _, entry := range entries {
		pid, ok := parseProcPID(entry.Name(), selfPID)
		if !ok {
			continue
		}
		stat, ok := readProcStat(root, entry.Name())
		if !ok {
			continue
		}
		tree.procs[pid] = stat
		tree.children[stat.ppid] = append(tree.children[stat.ppid], pid)
	}
	return tree, nil
}

func parseProcPID(name string, selfPID int) (int, bool) {
	pid, err := strconv.Atoi(name)
	return pid, err == nil && pid > 1 && pid != selfPID
}

func readProcStat(root *os.Root, pidDir string) (procStat, bool) {
	raw, err := root.ReadFile(filepath.Join(pidDir, "stat"))
	if err != nil {
		return procStat{}, false
	}
	return parseProcStat(string(raw))
}

func parseProcStat(raw string) (procStat, bool) {
	idx := strings.LastIndexByte(raw, ')')
	if idx < 0 {
		return procStat{}, false
	}
	fields := strings.Fields(raw[idx+1:])
	if len(fields) < 2 {
		return procStat{}, false
	}
	state := fields[0]
	if state == "Z" || state == "X" {
		return procStat{}, false
	}
	ppid, err := strconv.Atoi(fields[1])
	if err != nil {
		return procStat{}, false
	}
	return procStat{state: state, ppid: ppid}, true
}

func countUserProcesses(root *os.Root, tree *procTree, interactiveShells, managedRoots map[int]int) int {
	if len(tree.procs) == 0 {
		return 0
	}
	visited := make(map[int]bool, len(tree.procs))
	userCount := 0
	for shellPID := range interactiveShells {
		if _, exists := tree.procs[shellPID]; !exists {
			continue
		}
		visited[shellPID] = true
		userCount += countDescendants(tree.children, shellPID, visited)
	}
	for rootPID := range managedRoots {
		userCount += scanManagedRoot(root, tree.procs, tree.children, rootPID, visited)
	}
	for pid := range tree.procs {
		if !visited[pid] {
			userCount++
		}
	}
	return userCount
}

func scanManagedRoot(root *os.Root, procs map[int]procStat, children map[int][]int, rootPID int, visited map[int]bool) int {
	if _, exists := procs[rootPID]; !exists || visited[rootPID] {
		return 0
	}
	visited[rootPID] = true
	queue := []int{rootPID}
	count := 0
	for len(queue) > 0 {
		curr := queue[0]
		queue = queue[1:]
		for _, child := range children[curr] {
			if visited[child] {
				continue
			}
			visited[child] = true
			if hasIntegratedTerminalEnv(root, child) {
				count += countDescendants(children, child, visited)
				continue
			}
			queue = append(queue, child)
		}
	}
	return count
}

func countDescendants(children map[int][]int, rootPID int, visited map[int]bool) int {
	queue := append([]int(nil), children[rootPID]...)
	count := 0
	for len(queue) > 0 {
		curr := queue[0]
		queue = queue[1:]
		if visited[curr] {
			continue
		}
		visited[curr] = true
		count++
		queue = append(queue, children[curr]...)
	}
	return count
}

func hasIntegratedTerminalEnv(root *os.Root, pid int) bool {
	raw, err := root.ReadFile(filepath.Join(strconv.Itoa(pid), "environ"))
	if err != nil {
		return false
	}
	for entry := range bytes.SplitSeq(raw, []byte{0}) {
		switch string(entry) {
		case "FUSION_PROCESS_ORIGIN=user", "TERM_PROGRAM=vscode", "VSCODE_INJECTION=1":
			return true
		}
	}
	return false
}
