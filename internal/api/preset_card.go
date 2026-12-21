package api

import (
	"html/template"

	"github.com/tmac1973/llama-toolchest/internal/models"
)

// presetCard is the data of the preset_card partial: a curated list on
// the Download Models page whose models can come with a projector.
type presetCard struct {
	// Kind names the tab and the routes: "speech" for
	// /api/models/speech-presets and its /download.
	Kind      string
	Title     string
	Intro     template.HTML
	HideTitle string // tooltip of the Hide button
	// Columns are the list's own columns, between Model and VRAM.
	Columns      []presetColumn
	VRAMTitle    string
	LicenseTitle string
	Rows         []presetRow
	Build        int // the active llama.cpp build, 0 when unknown
}

// presetColumn is a column head and its tooltip.
type presetColumn struct{ Name, Title string }

// presetRow is one model of a presetCard.
type presetRow struct {
	Name, Desc string
	Lines      []presetLine // shown under the description
	Cells      []presetCell // one for each of the card's Columns
	VRAM       string
	License    string
	Size       string
	MinBuild   int
	Repo       string
	Downloaded bool
	// DownloadTitle is the Download button's tooltip.
	DownloadTitle string
}

// presetLine is a line under a model's description, with its CSS class.
type presetLine struct{ Class, Text string }

// presetCell is a cell of a presetCard's own column. Code sets it in
// <code>.
type presetCell struct {
	Text string
	Code bool
}

// presetDownloadTitle is the Download button's tooltip for a model with
// or without a projector.
func presetDownloadTitle(projector bool) string {
	if projector {
		return "Downloads the model and its projector. Both show in the Downloads list."
	}
	return "Downloads the model. It shows in the Downloads list."
}

// speechCard is the "Speech models" card.
func speechCard(presets []models.SpeechModelPreset, downloaded map[string]bool, build int) presetCard {
	c := presetCard{
		Kind:      "speech",
		Title:     "Speech models",
		Intro:     `Text-to-speech models for <code>/tts</code> and <code>/v1/audio/speech</code>. Download gets the model and its projector. The projector holds the audio decoder, and the model needs it to speak. A speech model only speaks. It does not chat.`,
		HideTitle: "Hide the list. The speech models you downloaded are on the Models tab.",
		Columns: []presetColumn{
			{"Languages", "Languages the model speaks. Some models take the language as lang. Others read it from the text."},
		},
		VRAMTitle:    "GPU memory used with the model loaded at its default settings (8192 context, 4 slots) and one speech request answered. Measured, not estimated.",
		LicenseTitle: "License of the weights. Apache-2.0 and MIT allow any use. Fish Audio Research allows only research and non-commercial use.",
		Build:        build,
	}
	for _, p := range presets {
		c.Rows = append(c.Rows, presetRow{
			Name: p.Name, Desc: p.Desc,
			Lines: []presetLine{{"rec-muted", p.Voice}},
			Cells: []presetCell{{Text: p.Languages}},
			VRAM:  p.VRAMLabel(), License: p.License, Size: p.SizeLabel(),
			MinBuild: p.MinBuild, Repo: p.Repo, Downloaded: downloaded[p.Repo],
			DownloadTitle: presetDownloadTitle(true),
		})
	}
	return c
}

// decisionCard is the "Decision models" card.
func decisionCard(presets []models.DecisionModelPreset, downloaded map[string]bool, build int) presetCard {
	c := presetCard{
		Kind:      "decision",
		Title:     "Decision models",
		Intro:     `Models that answer choice, yes/no and score questions with probabilities, at <code>/v1/systemone</code>. Most of them do not chat. Download gets the model and, if it reads images or audio, its projector. Each file was checked for its decision type.`,
		HideTitle: "Hide the list. The decision models you downloaded are on the Models tab.",
		Columns: []presetColumn{
			{"Reads", "What the model reads. Images and audio need the projector, which Download gets too."},
			{"Type", "The decision type in the file. llama-server uses it to read the questions and make the answers."},
		},
		VRAMTitle:    "GPU memory used with the model loaded at the settings it starts with (8192 context, 4 slots) and requests answered. Measured on two Radeon R9700 GPUs, not estimated.",
		LicenseTitle: "License of the weights. Apache-2.0 allows any use. Read the LFM 1.0 license before commercial use.",
		Build:        build,
	}
	for _, p := range presets {
		var lines []presetLine
		if p.Note != "" {
			lines = []presetLine{{"rec-slow", p.Note}}
		}
		c.Rows = append(c.Rows, presetRow{
			Name: p.Name, Desc: p.Desc,
			Lines: lines,
			Cells: []presetCell{{Text: p.Reads}, {Text: p.DecisionType, Code: true}},
			VRAM:  p.VRAMLabel(), License: p.License, Size: p.SizeLabel(),
			MinBuild: p.MinBuild, Repo: p.Repo, Downloaded: downloaded[p.Repo],
			DownloadTitle: presetDownloadTitle(p.MmprojFilename != ""),
		})
	}
	return c
}
