// Package profiles —— 模拟设备群定义文件（YAML）的加载。
// simagent（回放侧）与 runner（采集侧）共用同一份 profiles 文件：一份定义同时驱动
// 「被测的虚拟设备」与「执行采集轮的靶标清单」，两侧不可能漂移。
package profiles

import (
	"fmt"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"

	"mibui-fusion/testbed/simulator/internal/agent"
)

// File profiles 文件结构。
type File struct {
	// 说明字段（自由文本，不参与装配）
	Description string `yaml:"description"`
	// 默认值（设备节可覆盖）
	Defaults struct {
		Community string `yaml:"community"`
	} `yaml:"defaults"`
	Devices []agent.Personality `yaml:"devices"`
}

// Load 解析并校验 profiles 文件。语料路径相对 profiles 文件所在目录解析。
func Load(path string) (*File, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var f File
	if err := yaml.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if len(f.Devices) == 0 {
		return nil, fmt.Errorf("%s: 无 devices", path)
	}
	base := filepath.Dir(path)
	seenPort := map[int]bool{}
	for i := range f.Devices {
		d := &f.Devices[i]
		if d.Name == "" {
			return nil, fmt.Errorf("%s: device[%d] 缺 name", path, i)
		}
		if d.Port == 0 {
			return nil, fmt.Errorf("%s: device %s 缺 port（回环端口，≥1024）", path, d.Name)
		}
		if d.Port < 1024 || d.Port > 65535 {
			return nil, fmt.Errorf("%s: device %s port %d 越界", path, d.Name, d.Port)
		}
		if seenPort[d.Port] {
			return nil, fmt.Errorf("%s: device %s 端口 %d 重复（同端口多设备须各用独立 community）", path, d.Name, d.Port)
		}
		seenPort[d.Port] = true
		if d.Community == "" {
			d.Community = f.Defaults.Community
		}
		if d.Community == "" {
			return nil, fmt.Errorf("%s: device %s 缺 community（defaults.community 亦未设）", path, d.Name)
		}
		if d.Corpus == "" {
			return nil, fmt.Errorf("%s: device %s 缺 corpus", path, d.Name)
		}
		if !filepath.IsAbs(d.Corpus) {
			d.Corpus = filepath.Join(base, d.Corpus)
		}
	}
	return &f, nil
}
