// sysctl.go —— 靶机服务启停（testbed.md §4 授权工作流；验后即恢复；仅在 Linux 本机执行）。
package main

import (
	"os"
	"os/exec"
	"time"
)

func startExporter(bin, config, listen string, done chan error) *os.Process {
	cmd := exec.Command(bin, "--config.file="+config, "--web.listen-address="+listen)
	if err := cmd.Start(); err != nil {
		return nil
	}
	go func() { done <- cmd.Wait() }()
	return cmd.Process
}

func stopExporter(p *os.Process) {
	if p != nil {
		_ = p.Signal(os.Interrupt)
	}
}

func stopSnmpd() error {
	if _, err := exec.LookPath("systemctl"); err != nil {
		return err
	}
	return exec.Command("systemctl", "stop", "snmpd").Run()
}

func startSnmpd() error {
	return exec.Command("systemctl", "start", "snmpd").Run()
}

var _ = time.Now
