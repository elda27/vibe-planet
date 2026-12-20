//go:build windows

package agent

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modKernel32ConPTY        = windows.NewLazySystemDLL("kernel32.dll")
	procUpdateProcThreadAttr = modKernel32ConPTY.NewProc("UpdateProcThreadAttribute")
)

type windowsConPTY struct {
	outRead windows.Handle

	writeMu sync.Mutex
	inWrite windows.Handle

	consoleMu sync.Mutex
	hpc       windows.Handle

	jobMu sync.Mutex
	job   windows.Handle

	procMu     sync.Mutex
	procHandle windows.Handle

	readCloseOnce sync.Once
	done          chan struct{}
	exitCode      int
	waitErr       error
}

func updatePseudoConsoleAttr(list *windows.ProcThreadAttributeList, hpc windows.Handle) error {
	// PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE expects the HPCON handle value directly (not a pointer to it).
	r1, _, e1 := procUpdateProcThreadAttr.Call(
		uintptr(unsafe.Pointer(list)),
		0,
		uintptr(windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE),
		uintptr(hpc),
		unsafe.Sizeof(hpc),
		0,
		0,
	)
	if r1 == 0 {
		if e1 != nil && e1 != windows.ERROR_SUCCESS {
			return e1
		}
		return errors.New("UpdateProcThreadAttribute failed")
	}
	return nil
}

func buildUTF16EnvBlock(env []string) (*uint16, error) {
	normalized := normalizeWindowsEnv(env)
	if len(normalized) == 0 {
		buf := []uint16{0, 0}
		return &buf[0], nil
	}
	var block []uint16
	for _, entry := range normalized {
		if entry == "" {
			continue
		}
		encoded := utf16.Encode([]rune(entry))
		for _, r := range encoded {
			if r == 0 {
				return nil, errors.New("environment variable contains NUL byte")
			}
		}
		block = append(block, encoded...)
		block = append(block, 0)
	}
	block = append(block, 0)
	if len(block) < 2 {
		block = []uint16{0, 0}
	}
	return &block[0], nil
}

func createKillOnCloseJob() (windows.Handle, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0, err
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(
		job,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)),
		uint32(unsafe.Sizeof(info)),
	); err != nil {
		_ = windows.CloseHandle(job)
		return 0, err
	}
	return job, nil
}

func startPTYProcess(workDir, bin string, args, env []string, cols, rows uint16) (ptyBackend, error) {
	resolvedBin := bin
	if _, err := os.Stat(resolvedBin); err != nil {
		if looked, lerr := exec.LookPath(bin); lerr == nil {
			resolvedBin = looked
		}
	}

	app, cmdArgs := prepareWindowsPTYCommand(resolvedBin, args, os.Getenv("COMSPEC"))
	if _, err := os.Stat(app); err != nil {
		if looked, lerr := exec.LookPath(app); lerr == nil {
			app = looked
		}
	}

	var inRead, inWrite windows.Handle
	var outRead, outWrite windows.Handle

	if err := windows.CreatePipe(&inRead, &inWrite, nil, 0); err != nil {
		return nil, fmt.Errorf("create conpty input pipe: %w", err)
	}
	if err := windows.CreatePipe(&outRead, &outWrite, nil, 0); err != nil {
		_ = windows.CloseHandle(inRead)
		_ = windows.CloseHandle(inWrite)
		return nil, fmt.Errorf("create conpty output pipe: %w", err)
	}

	var hpc windows.Handle
	size := windows.Coord{X: int16(cols), Y: int16(rows)}
	if err := windows.CreatePseudoConsole(size, inRead, outWrite, 0, &hpc); err != nil {
		_ = windows.CloseHandle(inRead)
		_ = windows.CloseHandle(inWrite)
		_ = windows.CloseHandle(outRead)
		_ = windows.CloseHandle(outWrite)
		return nil, fmt.Errorf("CreatePseudoConsole failed (requires Windows 10 1809+): %w", err)
	}
	// Close ConPTY-side pipe ends in our process so ClosePseudoConsole cleanly triggers EOF on outRead.
	_ = windows.CloseHandle(inRead)
	_ = windows.CloseHandle(outWrite)

	cleanupOnErr := func() {
		windows.ClosePseudoConsole(hpc)
		_ = windows.CloseHandle(inWrite)
		_ = windows.CloseHandle(outRead)
	}

	attrList, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		cleanupOnErr()
		return nil, fmt.Errorf("NewProcThreadAttributeList: %w", err)
	}
	defer attrList.Delete()

	if err := updatePseudoConsoleAttr(attrList.List(), hpc); err != nil {
		cleanupOnErr()
		return nil, fmt.Errorf("attach pseudoconsole attribute: %w", err)
	}

	appPtr, err := windows.UTF16PtrFromString(app)
	if err != nil {
		cleanupOnErr()
		return nil, fmt.Errorf("encode executable path: %w", err)
	}
	cmdLine := windows.ComposeCommandLine(append([]string{app}, cmdArgs...))
	cmdLinePtr, err := windows.UTF16PtrFromString(cmdLine)
	if err != nil {
		cleanupOnErr()
		return nil, fmt.Errorf("encode command line: %w", err)
	}

	var dirPtr *uint16
	if workDir != "" {
		dirPtr, err = windows.UTF16PtrFromString(workDir)
		if err != nil {
			cleanupOnErr()
			return nil, fmt.Errorf("encode workDir: %w", err)
		}
	}

	envPtr, err := buildUTF16EnvBlock(env)
	if err != nil {
		cleanupOnErr()
		return nil, fmt.Errorf("encode env block: %w", err)
	}

	var si windows.StartupInfoEx
	si.StartupInfo.Cb = uint32(unsafe.Sizeof(si))
	si.ProcThreadAttributeList = attrList.List()

	var pi windows.ProcessInformation
	creationFlags := uint32(windows.EXTENDED_STARTUPINFO_PRESENT | windows.CREATE_UNICODE_ENVIRONMENT | windows.CREATE_SUSPENDED)
	if err := windows.CreateProcess(
		appPtr,
		cmdLinePtr,
		nil,
		nil,
		false,
		creationFlags,
		envPtr,
		dirPtr,
		&si.StartupInfo,
		&pi,
	); err != nil {
		cleanupOnErr()
		return nil, fmt.Errorf("CreateProcess for ConPTY: %w", err)
	}

	// Assign the child process to a kill-on-close Job Object BEFORE resuming its main thread
	// so all descendant processes spawned in the PTY are reliably terminated on Close/disconnect.
	job, jobErr := createKillOnCloseJob()
	if jobErr == nil && job != 0 {
		if err := windows.AssignProcessToJobObject(job, pi.Process); err != nil {
			_ = windows.CloseHandle(job)
			job = 0
		}
	}

	if _, err := windows.ResumeThread(pi.Thread); err != nil {
		if job != 0 {
			_ = windows.TerminateJobObject(job, 1)
			_ = windows.CloseHandle(job)
		}
		_ = windows.TerminateProcess(pi.Process, 1)
		_ = windows.CloseHandle(pi.Thread)
		_ = windows.CloseHandle(pi.Process)
		cleanupOnErr()
		return nil, fmt.Errorf("ResumeThread: %w", err)
	}
	_ = windows.CloseHandle(pi.Thread)

	ptyObj := &windowsConPTY{
		outRead:    outRead,
		inWrite:    inWrite,
		hpc:        hpc,
		job:        job,
		procHandle: pi.Process,
		done:       make(chan struct{}),
	}

	go func() {
		_, waitErr := windows.WaitForSingleObject(pi.Process, windows.INFINITE)
		var code uint32
		if waitErr == nil {
			_ = windows.GetExitCodeProcess(pi.Process, &code)
		}
		ptyObj.exitCode = int(code)
		ptyObj.waitErr = waitErr
		// Clean up any stray background children in the job and close ConPTY so Read() drains and receives EOF.
		ptyObj.closeJob(true)
		ptyObj.closeConsole()
		close(ptyObj.done)
	}()

	return ptyObj, nil
}

func (w *windowsConPTY) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	var n uint32
	err := windows.ReadFile(w.outRead, p, &n, nil)
	if n > 0 {
		return int(n), nil
	}
	if err != nil {
		if errors.Is(err, windows.ERROR_BROKEN_PIPE) || errors.Is(err, windows.ERROR_HANDLE_EOF) || errors.Is(err, windows.ERROR_INVALID_HANDLE) {
			return 0, io.EOF
		}
		return 0, err
	}
	return 0, io.EOF
}

func (w *windowsConPTY) Write(p []byte) (int, error) {
	w.writeMu.Lock()
	defer w.writeMu.Unlock()
	if w.inWrite == 0 {
		return 0, errors.New("terminal input closed")
	}
	total := 0
	for total < len(p) {
		var n uint32
		if err := windows.WriteFile(w.inWrite, p[total:], &n, nil); err != nil {
			return total, err
		}
		if n == 0 {
			return total, io.ErrShortWrite
		}
		total += int(n)
	}
	return total, nil
}

func (w *windowsConPTY) Resize(cols, rows uint16) error {
	w.consoleMu.Lock()
	defer w.consoleMu.Unlock()
	if w.hpc == 0 {
		return errors.New("terminal closed")
	}
	return windows.ResizePseudoConsole(w.hpc, windows.Coord{X: int16(cols), Y: int16(rows)})
}

func (w *windowsConPTY) Wait() (int, error) {
	<-w.done
	w.closeProcHandle()
	return w.exitCode, w.waitErr
}

func (w *windowsConPTY) Terminate() {
	w.closeJob(true)
	w.procMu.Lock()
	h := w.procHandle
	w.procMu.Unlock()
	if h != 0 {
		_ = windows.TerminateProcess(h, 1)
	}
	w.closeInput()
	w.closeConsole()
}

func (w *windowsConPTY) Close() error {
	w.closeInput()
	w.closeConsole()
	w.closeJob(true)
	w.readCloseOnce.Do(func() {
		if w.outRead != 0 {
			_ = windows.CloseHandle(w.outRead)
		}
	})
	w.closeProcHandle()
	return nil
}

func (w *windowsConPTY) closeInput() {
	w.writeMu.Lock()
	if w.inWrite != 0 {
		_ = windows.CloseHandle(w.inWrite)
		w.inWrite = 0
	}
	w.writeMu.Unlock()
}

func (w *windowsConPTY) closeConsole() {
	w.consoleMu.Lock()
	if w.hpc != 0 {
		windows.ClosePseudoConsole(w.hpc)
		w.hpc = 0
	}
	w.consoleMu.Unlock()
}

func (w *windowsConPTY) closeJob(terminate bool) {
	w.jobMu.Lock()
	if w.job != 0 {
		if terminate {
			_ = windows.TerminateJobObject(w.job, 1)
		}
		_ = windows.CloseHandle(w.job)
		w.job = 0
	}
	w.jobMu.Unlock()
}

func (w *windowsConPTY) closeProcHandle() {
	w.procMu.Lock()
	if w.procHandle != 0 {
		_ = windows.CloseHandle(w.procHandle)
		w.procHandle = 0
	}
	w.procMu.Unlock()
}
