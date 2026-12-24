package main

import (
	"errors"
	"io"
	"os"

	"golang.org/x/sys/unix"
)

const (
	workerUID         = 65546
	provisionUID      = 65532
	provisionGID      = 65532
	workerScanMount   = "/callback-deferral-scan"
	workerResumeMount = "/callback-deferral-resume"
	maxWorkerInput    = 512
)

func loadWorkerInputs(installed bool) (string, string, error) {
	if os.Geteuid() != workerUID || os.Getegid() != provisionGID {
		return "", "", errors.New("callback deferral worker requires its dedicated unprivileged identity")
	}
	readInput := readWorkerInput
	if installed {
		readInput = readInstalledWorkerInput
	}
	read, err := readInput(workerScanMount)
	if err != nil {
		return "", "", err
	}
	resume, err := readInput(workerResumeMount)
	if err != nil {
		return "", "", err
	}
	return read, resume, nil
}

func readWorkerInput(mount string) (string, error) {
	const directoryFlags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	parent, err := unix.Open(mount, directoryFlags, 0)
	if err != nil {
		return "", errWorkerConfig
	}
	defer unix.Close(parent)
	dir, err := unix.Openat(parent, "input", directoryFlags, 0)
	if err != nil {
		return "", errWorkerConfig
	}
	defer unix.Close(dir)
	var info unix.Stat_t
	var fs unix.Statfs_t
	if unix.Fstat(dir, &info) != nil || info.Uid != provisionUID || info.Gid != provisionGID || info.Mode&07777 != 02750 ||
		unix.Fstatfs(dir, &fs) != nil || fs.Flags&unix.ST_RDONLY == 0 {
		return "", errWorkerConfig
	}
	fd, err := unix.Openat(dir, "database-url", unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return "", errWorkerConfig
	}
	file := os.NewFile(uintptr(fd), "callback deferral database input")
	defer file.Close()
	return checkedWorkerInput(file, provisionUID)
}

func readInstalledWorkerInput(mount string) (string, error) {
	root, err := unix.Open(mount, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return "", errWorkerConfig
	}
	defer unix.Close(root)
	var fs unix.Statfs_t
	if unix.Fstatfs(root, &fs) != nil || fs.Flags&unix.ST_RDONLY == 0 {
		return "", errWorkerConfig
	}
	// Kubernetes atomically projects Secret items through relative symlinks.
	// Restrict resolution to the mounted volume, including its atomic update.
	fd, err := unix.Openat2(root, "database-url", &unix.OpenHow{
		Flags:   unix.O_RDONLY | unix.O_NONBLOCK | unix.O_CLOEXEC,
		Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_MAGICLINKS | unix.RESOLVE_NO_XDEV,
	})
	if err != nil {
		return "", errWorkerConfig
	}
	file := os.NewFile(uintptr(fd), "callback deferral database input")
	defer file.Close()
	return checkedWorkerInput(file, 0)
}

func checkedWorkerInput(file *os.File, owner uint32) (string, error) {
	var info unix.Stat_t
	fd := int(file.Fd())
	if unix.Fstat(fd, &info) != nil || info.Mode&(unix.S_IFMT|07777) != unix.S_IFREG|0440 || info.Uid != owner ||
		info.Gid != provisionGID || info.Nlink != 1 || info.Size <= 0 || info.Size > maxWorkerInput {
		return "", errWorkerConfig
	}
	body, err := io.ReadAll(io.LimitReader(file, maxWorkerInput+1))
	if err != nil || int64(len(body)) != info.Size {
		return "", errWorkerConfig
	}
	return string(body), nil
}
