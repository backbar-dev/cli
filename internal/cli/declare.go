package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/backbar-dev/circuit/backbar/declaration"
	"github.com/backbar-dev/cli/internal/errs"
	"github.com/backbar-dev/cli/internal/runx"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

// The CLI needs neither the environment nor the arguments of a health check.
// Only an executable named directly by the image is evidence of an HTTP client.
// Docker's inspect projection treats absent map keys as errors on dot access.
// Gas images still carry the earlier label. Either marker means the app's
// author supplies the declaration. Never read or convert the label here.
const imageFields = `{{with index . "Config"}}{"ports":{{json (index . "ExposedPorts")}},"volumes":{{json (index . "Volumes")}}
{{range $key, $_ := index . "Labels"}}{{if eq $key "run.backbar.declaration" "org.vps-app-kit.declaration"}},"declared":true{{break}}{{end}}{{end}}
{{with index . "Healthcheck"}}{{with index . "Test"}}{{if and (ge (len .) 2) (eq (index . 0) "CMD")}}
{{if eq (index . 1) "curl" "wget"
    "/bin/curl" "/bin/wget" "/usr/bin/curl" "/usr/bin/wget" "/usr/local/bin/curl" "/usr/local/bin/wget"}},"client":{{json (index . 1)}}{{end}}
{{end}}{{end}}{{end}}}{{end}}`

type imageFacts struct {
	Ports    map[string]struct{}
	Volumes  map[string]struct{}
	Declared bool
	Client   string
}

type declareOptions struct {
	image, name, title, class, healthPath string
	port                                  int
	dirs                                  map[string]*[]string
}

type DeclareResult struct {
	Draft bool   `json:"draft"`
	YAML  string `json:"yaml"`
}

func declareCmd(a *app) *cobra.Command {
	var opt declareOptions
	cmd := &cobra.Command{
		Use:   "declare --image IMAGE",
		Short: "Prepare a draft backbar.yaml from an image already on this computer",
		Long: "Prepare a draft backbar.yaml from a local image without starting it.\n" +
			"Check the app's instructions for writable folders. Docker may omit some.\n" +
			"For a database at /app/data/notes.db, give --sqlite the folder /app/data.\n" +
			"A draft does not move existing data or change the installed volumes.",
		Example: "  backbar declare --image notes:1 --sqlite /app/data --temp /tmp",
		Args:    cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			result := DeclareResult{Draft: true}
			facts, problem := inspectImage(c.Context(), opt.image)
			if problem == nil {
				result.YAML, problem = opt.draft(facts)
			}
			emit(a, "declare", result, problem, func(w io.Writer) {
				if problem == nil {
					fmt.Fprint(w, result.YAML)
				}
			})
			return done(a)
		},
	}
	f := cmd.Flags()
	f.StringVar(&opt.image, "image", "", "Image to inspect without pulling or running it")
	f.StringVar(&opt.name, "name", "", "App name, which defaults to the image's repository name")
	f.StringVar(&opt.title, "title", "", "Display name, which defaults to the app name")
	f.StringVar(&opt.class, "data-class", "personal", "Most sensitive information this copy will hold (none, personal or health)")
	f.IntVar(&opt.port, "port", 0, "HTTP port when the image omits it or exposes several")
	f.StringVar(&opt.healthPath, "health-path", "", "HTTP readiness path, required to replace a curl or wget check")
	opt.dirs = map[string]*[]string{
		"files":  f.StringArray("files", nil, "Data folder to back up as files"),
		"sqlite": f.StringArray("sqlite", nil, "Data folder whose backup must include SQLite"),
		"cache":  f.StringArray("cache", nil, "Cache folder to keep without backup"),
		"temp":   f.StringArray("temp", nil, "Temporary folder emptied at each start"),
	}
	return cmd
}

// Put a bound on the projected metadata, as on the file itself.
type imageBuffer struct{ data bytes.Buffer }

func (b *imageBuffer) Write(p []byte) (int, error) {
	if b.data.Len()+len(p) > declaration.MaxFileBytes {
		return 0, fmt.Errorf("image metadata too large")
	}
	return b.data.Write(p)
}

// Resolve the endpoint from local context metadata. Bind the next call to
// that socket so changing the active context cannot change the image source.
func dockerSocket(ctx context.Context) string {
	host := os.Getenv("DOCKER_HOST")
	if host == "" || os.Getenv("DOCKER_CONTEXT") != "" {
		var out imageBuffer
		// A named context takes precedence over any inherited host.
		opts := runx.Opts{Stdout: &out, Timeout: 5 * time.Second, Env: []string{"DOCKER_HOST="}}
		r := runx.Run(ctx, opts, "docker", "context", "inspect", "--format", `{{(index .Endpoints "docker").Host}}`)
		if !r.OK() {
			return ""
		}
		host = strings.TrimSuffix(out.data.String(), "\n")
	}
	if !strings.HasPrefix(host, "unix:///") || len(host) == len("unix:///") || strings.ContainsAny(host, "\x00\r\n") {
		return ""
	}
	return host
}

func inspectImage(ctx context.Context, ref string) (imageFacts, *errs.Error) {
	var out imageBuffer
	var facts imageFacts
	if ref == "" || strings.HasPrefix(ref, "-") || strings.ContainsAny(ref, " \r\n\t") {
		return facts, errs.New(errs.Usage, "Give --image the name of one local image.", "An image name is required.")
	}
	socket := dockerSocket(ctx)
	if socket == "" {
		return facts, errs.New(errs.PrereqMissing, "Select a local Docker context with a Unix socket.", "A local Docker socket is required.")
	}
	opts := runx.Opts{Stdout: &out, Timeout: 15 * time.Second, Env: []string{"DOCKER_HOST=", "DOCKER_CONTEXT="}}
	result := runx.Run(ctx, opts, "docker", "--host", socket, "image", "inspect", "--format", imageFields, "--", ref)
	if !result.OK() || json.Unmarshal(out.data.Bytes(), &facts) != nil {
		return facts, errs.New(errs.PrereqMissing, "Check the local image and Docker installation.", "Docker could not supply the image details.")
	}
	if facts.Declared {
		return facts, errs.New(errs.Usage, "Use the declaration supplied by the app's author.", "This image already carries a Backbar declaration.")
	}
	return facts, nil
}

func (o declareOptions) draft(f imageFacts) (string, *errs.Error) {
	if o.name == "" {
		repo, _, _ := strings.Cut(o.image, "@")
		o.name, _, _ = strings.Cut(path.Base(repo), ":")
	}
	if o.title == "" {
		o.title = o.name
	}
	if o.port == 0 {
		if len(f.Ports) == 1 {
			for name := range f.Ports {
				if n, ok := strings.CutSuffix(name, "/tcp"); ok {
					o.port, _ = strconv.Atoi(n)
				}
			}
		}
		if o.port == 0 {
			return "", errs.New(errs.Usage, "Give --port the HTTP port inside the container.", "The image does not identify a single HTTP port.")
		}
	}
	site := map[string]any{}
	if o.port != 8080 {
		site["port"] = o.port
	}
	// The inherited check might target another path or require arguments
	// we deliberately do not inspect. Do not silently replace it with GET /.
	if o.healthPath == "" {
		if f.Client != "" {
			return "", errs.New(errs.Usage, "Give --health-path the HTTP endpoint to use instead.", "The image already checks readiness with %s.", f.Client)
		}
		o.healthPath = "/"
	}
	health := map[string]any{}
	if o.healthPath != "/" {
		health["path"] = o.healthPath
	}
	address := "http://127.0.0.1:" + strconv.Itoa(o.port) + o.healthPath
	switch path.Base(f.Client) {
	case "curl":
		health["command"] = []string{"CMD", f.Client, "-fsS", address}
	case "wget":
		health["command"] = []string{"CMD", f.Client, "-q", "-O", "/dev/null", address}
	}
	if len(health) > 0 {
		site["health"] = health
	}
	doc := map[string]any{"backbar": 1, "name": o.name, "title": o.title, "site": site, "data": map[string]string{"class": o.class},
		"routes": []map[string]any{{"path": "/**", "methods": []string{"any"}, "who": "user"}}}
	// The administrator supplies each folder's purpose. Inspecting a mount
	// cannot tell us whether discarding its contents is safe.
	// Images may also write to paths they do not advertise, such as
	// /tmp. Require a choice for every advertised volume and honour
	// additional explicit paths under the same declaration checks.
	kinds := map[string]string{}
	for dir := range f.Volumes {
		kinds[dir] = ""
	}
	for kind, dirs := range o.dirs {
		for _, dir := range *dirs {
			if kinds[dir] != "" {
				return "", errs.New(errs.Usage, "Choose one use for each folder.", "A folder has more than one use.")
			}
			kinds[dir] = kind
		}
	}
	var storage []map[string]string
	for _, dir := range slices.Sorted(maps.Keys(kinds)) {
		kind := kinds[dir]
		entry := map[string]string{"path": dir, "kind": kind}
		switch kind {
		case "":
			return "", errs.New(errs.Usage, "Choose --files, --sqlite, --cache or --temp for each folder.", "The image declares a folder at %q.", dir)
		case "files":
			entry["kind"] = "data"
		case "sqlite":
			entry["kind"] = "data"
			entry["backup"] = "sqlite"
		}
		storage = append(storage, entry)
	}
	if len(storage) > 0 {
		doc["storage"] = storage
	}
	data, err := yaml.Marshal(doc)
	if err != nil {
		return "", errs.New(errs.Internal, "", "Cannot write the draft.")
	}
	if err := declaration.CheckFile(data).Err(); err != nil {
		return "", errs.New(errs.ChecksFailed, "Check the image details and your choices.", "%v", err)
	}
	return string(data), nil
}
