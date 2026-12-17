//go:build mage

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	// mage:import
	build "github.com/grafana/grafana-plugin-sdk-go/build"
	"github.com/magefile/mage/mg"
	"github.com/magefile/mage/sh"
)

// kernelTags links the Databricks SQL kernel, which Lakehouse//RT warehouses require, and uses the pure Go
// user and DNS lookups so static Linux binaries don't depend on the build machine's glibc at runtime.
const kernelTags = "arrow_json_stdlib,databricks_kernel,osusergo,netgo"

// Kernel builds the backend with the Databricks SQL kernel (CGO). Each target needs a C toolchain for its
// platform; set KERNEL_CC to the C compiler when cross-compiling with a non-default toolchain.
type Kernel mg.Namespace

// Linux builds the kernel-enabled backend for Linux on AMD64.
func (Kernel) Linux() error { return buildKernel("linux", "amd64") }

// LinuxARM builds the kernel-enabled backend for Linux on ARM.
func (Kernel) LinuxARM() error { return buildKernel("linux", "arm") }

// LinuxARM64 builds the kernel-enabled backend for Linux on ARM64.
func (Kernel) LinuxARM64() error { return buildKernel("linux", "arm64") }

// Windows builds the kernel-enabled backend for Windows on AMD64 (requires a MinGW-w64 toolchain).
func (Kernel) Windows() error { return buildKernel("windows", "amd64") }

// Darwin builds the kernel-enabled backend for macOS on AMD64.
func (Kernel) Darwin() error { return buildKernel("darwin", "amd64") }

// DarwinARM64 builds the kernel-enabled backend for macOS on ARM64.
func (Kernel) DarwinARM64() error { return buildKernel("darwin", "arm64") }

// Native builds the kernel-enabled backend for the current platform.
func (Kernel) Native() error { return buildKernel(runtime.GOOS, runtime.GOARCH) }

// Hello prints a message (shows that you can define custom Mage targets).
func Hello() {
	fmt.Println("hello plugin developer!")
}

// Default builds the kernel-enabled backend for the current platform.
var Default = Kernel.Native

func buildKernel(goos, goarch string) error {
	exe, err := executableName(goos, goarch)
	if err != nil {
		return err
	}

	ldflags := []string{"-w", "-s"}
	switch {
	case goos == "darwin":
	case goos == "linux" && goarch == "arm":
		// Linked dynamically: a static glibc build with the kernel archive crashes on 32-bit ARM.
	default:
		// Linux binaries must also run on musl based images (Alpine), Windows binaries without MinGW DLLs.
		ldflags = append(ldflags, `-extldflags "-static"`)
	}
	vars, err := buildInfoVars()
	if err != nil {
		return err
	}
	keys := make([]string, 0, len(vars))
	for key := range vars {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		ldflags = append(ldflags, fmt.Sprintf("-X '%s=%s'", key, vars[key]))
	}

	env := map[string]string{"CGO_ENABLED": "1", "GOOS": goos, "GOARCH": goarch}
	if cc := crossCompiler(goos, goarch); cc != "" {
		env["CC"] = cc
	}
	if err := sh.RunWithV(env, "go", "build",
		"-o", filepath.Join("dist", exe),
		"-tags", kernelTags,
		"-ldflags", strings.Join(ldflags, " "),
		"./pkg",
	); err != nil {
		return err
	}
	return build.Build{}.GenerateManifestFile()
}

// crossCompiler returns the C compiler for the target. KERNEL_CC wins (CC itself would also be used by mage to
// compile this file); otherwise cross builds from Linux use the Debian/Ubuntu cross compiler package names.
func crossCompiler(goos, goarch string) string {
	if cc := os.Getenv("KERNEL_CC"); cc != "" {
		return cc
	}
	if runtime.GOOS != "linux" || (goos == runtime.GOOS && goarch == runtime.GOARCH) {
		return ""
	}
	return map[string]string{
		"linux/arm64":   "aarch64-linux-gnu-gcc",
		"linux/arm":     "arm-linux-gnueabihf-gcc",
		"windows/amd64": "x86_64-w64-mingw32-gcc", // needs mingw-w64 >= 14 (e.g. Fedora); Debian/Ubuntu's is too old
	}[goos+"/"+goarch]
}

// executableName follows the SDK naming: <executable>_<os>_<arch>[.exe].
func executableName(goos, goarch string) (string, error) {
	var pluginJSON struct {
		Executable string `json:"executable"`
	}
	if err := readJSON(filepath.Join("src", "plugin.json"), &pluginJSON); err != nil {
		return "", err
	}
	exe := fmt.Sprintf("%s_%s_%s", pluginJSON.Executable, goos, goarch)
	if goos == "windows" {
		exe += ".exe"
	}
	return exe, nil
}

// buildInfoVars sets the same build information as the SDK build targets.
func buildInfoVars() (map[string]string, error) {
	var pluginJSON struct {
		ID string `json:"id"`
	}
	if err := readJSON(filepath.Join("src", "plugin.json"), &pluginJSON); err != nil {
		return nil, err
	}
	var packageJSON struct {
		Version string `json:"version"`
	}
	if err := readJSON("package.json", &packageJSON); err != nil {
		return nil, err
	}
	info, err := json.Marshal(build.Info{
		Time:     time.Now().UnixMilli(),
		PluginID: pluginJSON.ID,
		Version:  packageJSON.Version,
	})
	if err != nil {
		return nil, err
	}
	return map[string]string{
		"main.pluginID": pluginJSON.ID,
		"main.version":  packageJSON.Version,
		"github.com/grafana/grafana-plugin-sdk-go/build.buildInfoJSON": string(info),
	}, nil
}

func readJSON(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}
