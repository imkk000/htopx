package main

import (
	"encoding/json"
	"flag"
	"log"
	"os"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/imkk000/htopx/internal/gpu"
	"github.com/imkk000/htopx/internal/report"
	"github.com/imkk000/htopx/internal/sysinfo"
	"github.com/imkk000/htopx/internal/ui"
)

func main() {
	delay := flag.Int("d", 15, "update delay in tenths of seconds")
	tree := flag.Bool("t", false, "start in tree view")
	hideThreads := flag.Bool("H", false, "hide user threads")
	kernel := flag.Bool("K", false, "show kernel threads")
	mini := flag.Bool("m", false, "start in mini mode (totals and top consumers only)")
	noGPU := flag.Bool("no-gpu", false, "disable NVIDIA GPU monitoring")
	asJSON := flag.Bool("json", false, "print one mini-mode sample as JSON and exit")
	flag.Parse()
	log.SetFlags(0)
	log.SetPrefix("htopx: ")

	opts := ui.Options{
		Delay:       time.Duration(max(*delay, 1)) * 100 * time.Millisecond,
		ShowThreads: !*hideThreads,
		ShowKernel:  *kernel,
		Tree:        *tree,
		Mini:        *mini,
	}
	var monitor *gpu.Monitor
	if !*noGPU {
		m, err := gpu.Open()
		if err != nil {
			log.Println("gpu monitoring disabled:", err)
		}
		monitor = m
	}
	if *asJSON {
		if err := printJSON(monitor, opts.Delay); err != nil {
			log.Fatal(err)
		}
		return
	}
	if err := run(monitor, opts); err != nil {
		log.Fatal(err)
	}
}

func run(monitor *gpu.Monitor, opts ui.Options) error {
	defer monitor.Close()
	_, err := tea.NewProgram(ui.New(sysinfo.NewSampler(), monitor, opts)).Run()
	return err
}

func printJSON(monitor *gpu.Monitor, delay time.Duration) error {
	defer monitor.Close()
	sampler := sysinfo.NewSampler()
	if _, err := sampler.Sample(); err != nil {
		return err
	}
	monitor.Sample()
	time.Sleep(delay)
	snap, err := sampler.Sample()
	if err != nil {
		return err
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(report.Build(snap, monitor.Sample(), time.Now()))
}
