package shell

// browserValue describes one per-user Windows registry value. Keep the
// layout independent of the registry so cross-builds can test it too.
type browserValue struct {
	key, name, value string
}

const registeredApps = `Software\RegisteredApplications`

func (b BrowserOptions) clientKey() string {
	return `Software\Clients\StartMenuInternet\` + b.ID
}

func (b BrowserOptions) registration(exe string) []browserValue {
	client := b.clientKey()
	caps := client + `\Capabilities`
	link, doc := b.ID+".URL", b.ID+".HTML"
	command := `"` + exe + `"`
	icon := command + ",0"
	entries := []browserValue{
		{client, "", b.Name},
		{client + `\DefaultIcon`, "", icon},
		{client + `\shell\open\command`, "", command},
		{caps, "ApplicationName", b.Name},
		{caps, "ApplicationDescription", b.Description},
		{caps, "ApplicationIcon", icon},
		{caps + `\Startmenu`, "StartMenuInternet", b.ID},
		{caps + `\URLAssociations`, "http", link},
		{caps + `\URLAssociations`, "https", link},
	}
	for _, ext := range []string{".htm", ".html", ".xht", ".xhtml"} {
		entries = append(entries, browserValue{caps + `\FileAssociations`, ext, doc})
	}
	for _, class := range []struct{ progID, title, flag string }{
		{link, "URL:" + b.Name, "--open-url"},
		{doc, b.Name + " HTML Document", "--open-file"},
	} {
		key := `Software\Classes\` + class.progID
		entries = append(entries,
			browserValue{key, "", class.title},
			browserValue{key + `\DefaultIcon`, "", icon},
			browserValue{key + `\Application`, "ApplicationName", b.Name},
			browserValue{key + `\Application`, "ApplicationIcon", icon},
			browserValue{key + `\shell\open\command`, "", command + " " + class.flag + ` "%1"`},
		)
	}
	// Publish the capabilities last, after both commands are available.
	return append(entries,
		browserValue{`Software\Classes\` + link, "URL Protocol", ""},
		browserValue{registeredApps, b.Name, caps},
	)
}
