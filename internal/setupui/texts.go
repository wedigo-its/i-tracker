// texts.go
// The words of the setup box in German and English
// Version: 2026.11.30

package setupui

// Each line is a key of the product's catalog (internal/i18n/locales, msg.setup.*),
// in German and English; English is the fallback. Failures shown to the user are keys
// as well: the reason with its details goes to the log, in English, and the box
// says in plain words what it means for the person in front of it.

import (
	"strings"

	"i-tracker/internal/i18n"
)

// Text names one line of the box.
type Text string

const (
	TextChecking    Text = "checking"
	TextCopying     Text = "copying"
	TextStopping    Text = "stopping"
	TextClosing     Text = "closing" // i-Tracker runs in a console window and is ended
	TextReplacing   Text = "replacing"
	TextConfiguring Text = "configuring"
	TextStarting    Text = "starting"
	TextFinishing   Text = "finishing"
	TextDone        Text = "done"
	TextUpdated     Text = "updated"
	TextRepaired    Text = "repaired"
	TextNewer       Text = "newer"
	TextRemoving    Text = "removing"
	TextRemoved     Text = "removed"

	TextFailedKept   Text = "failed_kept"   // nothing changed, the old version runs on
	TextFailedBack   Text = "failed_back"   // rolled back to the old version
	TextFailedBroken Text = "failed_broken" // neither the new nor the old version runs
	TextFailedFresh  Text = "failed_fresh"  // there was no old version, and nothing is left behind
	TextFailedRemove Text = "failed_remove"
	TextFailedBusy   Text = "failed_busy" // another setup is running

	textClose   Text = "close"
	textOpenLog Text = "open_log"
)

// texts names the catalog key of each line (internal/i18n/locales, msg.setup.*).
var texts = map[Text]string{
	TextChecking:     "msg.setup.checking",
	TextCopying:      "msg.setup.copying",
	TextStopping:     "msg.setup.stopping",
	TextClosing:      "msg.setup.closing",
	TextReplacing:    "msg.setup.replacing",
	TextConfiguring:  "msg.setup.configuring",
	TextStarting:     "msg.setup.starting",
	TextFinishing:    "msg.setup.finishing",
	TextDone:         "msg.setup.done",
	TextUpdated:      "msg.setup.updated",
	TextRepaired:     "msg.setup.repaired",
	TextNewer:        "msg.setup.newer",
	TextRemoving:     "msg.setup.removing",
	TextRemoved:      "msg.setup.removed",
	TextFailedKept:   "msg.setup.failed_kept",
	TextFailedBack:   "msg.setup.failed_back",
	TextFailedBroken: "msg.setup.failed_broken",
	TextFailedFresh:  "msg.setup.failed_fresh",
	TextFailedRemove: "msg.setup.failed_remove",
	TextFailedBusy:   "msg.setup.failed_busy",
	textClose:        "msg.setup.close",
	textOpenLog:      "msg.setup.open_log",
}

// LangOf picks the language for a locale name such as "de-DE".
func LangOf(locale string) string {
	if strings.HasPrefix(strings.ToLower(locale), "de") {
		return i18n.DE
	}
	return i18n.EN
}

func (t Text) in(lang string) string {
	if key, ok := texts[t]; ok {
		if s, ok := i18n.Lookup(lang, key); ok {
			return s
		}
	}
	return string(t)
}
