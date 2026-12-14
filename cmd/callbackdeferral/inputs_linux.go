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
)

func loadWorkerInputs() (string, string, error) {
	if os.Geteuid() != workerUID || os.Getegid() != provisionGID {
		return "", "", errors.New("callback deferral worker requires its dedicated unprivileged identity")
	}
	read, err := readWorkerInput(workerScanMount)
	if err != nil {
		return "", "", err
	}
	resume, err := readWorkerInput(workerResumeMount)
	if err != nil {
		return "", "", err
	}
	return read, resume, nil
}

func readWorkerInput(mount string) (string, error) {
	const directoryFlags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	const maxInput = 512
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
	if unix.Fstat(fd, &info) != nil || info.Mode&(unix.S_IFMT|07777) != unix.S_IFREG|0440 || info.Uid != provisionUID ||
		info.Gid != provisionGID || info.Nlink != 1 || info.Size <= 0 || info.Size > maxInput {
		return "", errWorkerConfig
	}
	body, err := io.ReadAll(io.LimitReader(file, maxInput+1))
	if err != nil || int64(len(body)) != info.Size {
		return "", errWorkerConfig
	}
	return string(body), nil
}
