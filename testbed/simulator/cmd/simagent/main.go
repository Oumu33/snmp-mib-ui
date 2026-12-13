// simagent —— walk 回放模拟器（命令行入口）。
//
// 把 profiles 文件定义的 N 台虚拟设备拉起为 UDP 监听（仅 127.0.0.1），
// 对外提供 v1/v2c GET / GETNEXT / GETBULK 应答（语料回放语义，见 internal/agent）。
//
//	simagent -profiles corpus/profiles/demo6.yaml          # 前台服务，Ctrl-C 退出
//	simagent -profiles ... -list                            # 只列出设备清单
//	simagent -profiles ... -only sim-linux-01               # 只起指定设备
//
// 定位红线：纯开发测试基建——不进组件注册表、不进生产部署清单、只绑回环（round12 2.2-2 / 2.3）。
package main

import (
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"mibui-fusion/testbed/simulator/internal/agent"
	"mibui-fusion/testbed/simulator/internal/corpus"
	"mibui-fusion/testbed/simulator/internal/profiles"
)

func main() {
	profilesPath := flag.String("profiles", "", "profiles 文件（YAML，设备群定义）")
	list := flag.Bool("list", false, "只列出设备清单不启动")
	only := flag.String("only", "", "逗号分隔：只起指定 name 的设备")
	bind := flag.String("bind", "127.0.0.1", "监听地址（默认仅回环；改绑非回环须自担风险并留痕）")
	flag.Parse()

	if *profilesPath == "" {
		fmt.Fprintln(os.Stderr, "simagent: 需要 -profiles（见 -h）")
		os.Exit(2)
	}
	pf, err := profiles.Load(*profilesPath)
	fatalIf(err)

	devices := filter(pf.Devices, *only)
	if *list {
		for _, d := range devices {
			fmt.Printf("%-28s udp/%s:%-6d corpus=%s if_clone=%d community=%s\n",
				d.Name, *bind, d.Port, d.Corpus, d.IfClone, d.Community)
		}
		return
	}

	srv := &agent.Server{}
	loaded := map[string]*corpus.File{} // 同路径语料只载一次（fail-closed 自检也只跑一次）
	for _, p := range devices {
		f, ok := loaded[p.Corpus]
		if !ok {
			var err error
			f, err = corpus.Load(p.Corpus) // 载入即自检：红线一/二 fail-closed
			fatalIf(err)
			loaded[p.Corpus] = f
		}
		dev, err := agent.BuildDevice(p, f)
		fatalIf(err)
		srv.Register(dev)
	}
	if err := srv.Start(); err != nil {
		fatalIf(err)
	}
	fmt.Printf("simagent: %d 台虚拟设备已就绪（bind=%s，回放语义 v1/v2c GET/GETNEXT/GETBULK）\n", len(devices), *bind)
	for _, p := range devices {
		f := loaded[p.Corpus]
		fmt.Printf("  %-28s udp/%s:%-6d corpus=%s (%s)\n", p.Name, *bind, p.Port, corpusID(p), f.Summarize())
	}
	fmt.Println("模拟器证据定位提醒：本引擎输出的一切结果属模拟器证据，不构成真机验收证据（round12 红线）。")

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	<-sig
	srv.Close()
	fmt.Println("simagent: 已退出")
}

func corpusID(p agent.Personality) string {
	// 摘要只显示文件名，完整元数据在载入时已 fail-closed 校验
	base := p.Corpus
	for i := len(base) - 1; i >= 0; i-- {
		if base[i] == '/' {
			base = base[i+1:]
			break
		}
	}
	return base
}

func filter(all []agent.Personality, only string) []agent.Personality {
	if only == "" {
		return all
	}
	want := map[string]bool{}
	for _, n := range splitComma(only) {
		want[n] = true
	}
	var out []agent.Personality
	for _, p := range all {
		if want[p.Name] {
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		fmt.Fprintf(os.Stderr, "simagent: -only 没有匹配到任何设备\n")
		os.Exit(2)
	}
	return out
}

func splitComma(s string) []string {
	var out []string
	cur := ""
	for _, c := range s {
		if c == ',' {
			out = append(out, cur)
			cur = ""
			continue
		}
		cur += string(c)
	}
	if cur != "" {
		out = append(out, cur)
	}
	return out
}

func fatalIf(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "simagent: "+err.Error())
		os.Exit(1)
	}
}
