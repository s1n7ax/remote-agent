package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"mime"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/s1n7ax/sprintmind/internal/domain"
)

// TicketFile is one file the board keeps for a ticket, as the Manager sees
// it. A file the board points to but cannot find has Missing set and no
// link; its ID is empty when nothing stored matches it.
type TicketFile struct {
	ID   string `json:"id,omitempty"`
	Name string `json:"name"`
	MIME string `json:"mime,omitempty"`
	Size int64  `json:"size"`
	// From says where the file comes from, one entry per use.
	From    []string `json:"from"`
	Missing string   `json:"missing,omitempty"`
	Link    string   `json:"link,omitempty"`
}

// ticketFiles lists every file the board keeps for ticket tc: the files of
// every proof, the ticket images, prototype screenshots, round files, round
// preview images and uploads attached to nothing, in that order. References that
// resolve to nothing are listed as missing; none of them is an error.
func (o *Orchestrator) ticketFiles(ctx context.Context, tc TicketContext) ([]TicketFile, error) {
	arts, err := o.st.TicketArtifacts(ctx, tc.Ticket.ID)
	if err != nil {
		return nil, err
	}
	proofs, err := o.st.Proofs(ctx, tc.Ticket.ID)
	if err != nil {
		return nil, err
	}
	stored := make(map[string]domain.Artifact, len(arts))
	for _, a := range arts {
		stored[a.ID] = a
	}
	files := []TicketFile{}
	index := map[string]int{} // artifact id -> position in files
	// use records that artifact id serves from; an id with no stored file is
	// listed once as missing, named by fallback.
	use := func(id, from, fallback string) {
		if i, ok := index[id]; ok {
			files[i].From = append(files[i].From, from)
			return
		}
		index[id] = len(files)
		a, ok := stored[id]
		if !ok {
			files = append(files, TicketFile{ID: id, Name: fallback, From: []string{from},
				Missing: "the board points to this file, but no stored file has this id"})
			return
		}
		f := TicketFile{ID: id, Name: a.Name, MIME: a.MIME, Size: a.Size, From: []string{from}}
		if _, err := os.Stat(o.ArtifactPath(id)); err != nil {
			f.Missing = "the stored file's contents are gone"
		} else {
			f.Link = o.artifactLink(id)
		}
		files = append(files, f)
	}

	for i, p := range proofs {
		latest := ""
		if i == len(proofs)-1 {
			latest = ", the latest"
		}
		label := fmt.Sprintf("proof %d of %d%s (verify run %d, %s, %s)", i+1, len(proofs), latest, p.RunID, p.Verdict,
			p.CreatedAt.UTC().Format("2006-01-02 15:04 UTC"))
		own := make([]domain.Artifact, 0, len(p.Files))
		for _, id := range p.Files {
			use(id, label, id)
			if a, ok := stored[id]; ok {
				own = append(own, a)
			}
		}
		// Every image the report shows that points at no stored file of
		// this ticket is missing, as the Proof tab shows it unavailable;
		// each such link is listed once.
		broken := map[string]bool{}
		mapImages(ResolveProofImages(p.Report, own), func(r imageRef) string {
			id, ok := strings.CutPrefix(r.url, artifactURLPrefix)
			if ok {
				if _, found := stored[id]; found {
					return r.m[0]
				}
			}
			if broken[r.url] {
				return r.m[0]
			}
			broken[r.url] = true
			name := path.Base(r.url)
			if strings.HasPrefix(r.url, "data:") || name == "." || name == "/" {
				name = "inline image"
			}
			files = append(files, TicketFile{Name: name, From: []string{"image in the report of " + label},
				Missing: fmt.Sprintf("the report links to %q, which matches no stored file", short(r.url, 200))})
			return r.m[0]
		})
	}

	sentBy := map[int][]string{}
	for _, cr := range tc.ChangeRequests {
		for _, n := range cr.Images {
			sentBy[n] = append(sentBy[n], fmt.Sprintf("change request %d", cr.N))
		}
	}
	for _, im := range tc.Images {
		from := fmt.Sprintf("ticket image %d", im.N)
		if s := sentBy[im.N]; len(s) > 0 {
			from += ", sent with " + strings.Join(s, " and ")
		}
		use(im.ArtifactID, from, im.Name)
	}
	for _, p := range tc.Prototypes {
		for i, id := range p.Artifacts {
			use(id, fmt.Sprintf("prototype %q, screenshot %d", p.Name, i+1), id)
		}
	}
	for _, rd := range tc.Rounds {
		for _, id := range rd.Files {
			use(id, fmt.Sprintf("round %d", rd.N), id)
		}
		for _, q := range rd.Tree.Questions {
			for _, op := range q.Options {
				if op.Preview != nil && op.Preview.Image != "" {
					use(op.Preview.Image, fmt.Sprintf("round %d preview, question %q, option %q", rd.N, q.ID, op.ID), op.Preview.Image)
				}
			}
		}
	}
	for _, a := range arts {
		if _, ok := index[a.ID]; !ok {
			use(a.ID, fmt.Sprintf("uploaded by run %d, not attached to anything", a.RunID), a.Name)
		}
	}
	return files, nil
}

// artifactLink is the in-app URL that opens an artifact for a logged-in
// browser.
func (o *Orchestrator) artifactLink(id string) string {
	return o.cfg.PublicURL + artifactURLPrefix + id
}

// short cuts s to at most n bytes.
func short(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// textMIME reports whether a file of type mt is read as text. HTML and SVG
// count: the Manager reads them, it never renders them.
func textMIME(mt string) bool {
	mt, _, _ = mime.ParseMediaType(mt)
	switch {
	case strings.HasPrefix(mt, "text/"), strings.HasSuffix(mt, "+json"), strings.HasSuffix(mt, "+xml"):
		return true
	}
	switch mt {
	case "application/json", "application/xml", "application/javascript", "application/x-javascript",
		"application/yaml", "application/x-yaml", "application/toml", "application/x-sh", "application/x-ndjson":
		return true
	}
	return false
}

// imageMIME reports whether a file of type mt is an image the agents can
// look at (SVG is read as text).
func imageMIME(mt string) bool {
	mt, _, _ = mime.ParseMediaType(mt)
	return imageExt[mt] != ""
}

// OpenedFile is what the Manager's open_file tool returns.
type OpenedFile struct {
	File TicketFile `json:"file"`
	// Path is the copy in the Manager's own clone; empty when it cannot be
	// opened.
	Path string `json:"path,omitempty"`
	// Note says how to read the copy, or why the file cannot be opened.
	Note string `json:"note"`
}

// openedFilesDir is where open_file puts copies, inside the Manager's clone
// (.ship/ is git-ignored there).
const openedFilesDir = ".ship/ticket-files"

// unsafeName matches what a copied file's name may not hold.
var unsafeName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// ToolOpenFile copies one file of a ticket on the Manager's board into the
// Manager's own clone, so it reads it with its file-reading tool. It
// changes nothing on the board. A missing file, one that is neither text
// nor an image, or an image for a model that cannot see images, is not
// copied: the result says why.
func (o *Orchestrator) ToolOpenFile(ctx context.Context, runID, ticketID int64, fileID string) (OpenedFile, error) {
	ar, err := o.managerRun(runID)
	if err != nil {
		return OpenedFile{}, err
	}
	t, err := o.boardTicket(ctx, ar.project.ID, ticketID)
	if err != nil {
		return OpenedFile{}, err
	}
	tc, err := o.ticketContext(ctx, t.ID)
	if err != nil {
		return OpenedFile{}, err
	}
	files, err := o.ticketFiles(ctx, tc)
	if err != nil {
		return OpenedFile{}, err
	}
	var f TicketFile
	found := false
	for _, c := range files {
		if c.ID != "" && c.ID == fileID {
			f, found = c, true
			break
		}
	}
	if !found {
		return OpenedFile{}, invalid("ticket #%d has no file %q; the ticket tool lists its files and their ids", t.ID, fileID)
	}
	out := OpenedFile{File: f}
	switch {
	case f.Missing != "":
		out.Note = "This file cannot be opened: " + f.Missing + "."
		return out, nil
	case imageMIME(f.MIME):
		if !o.SeesImages(ar.run.Agent, ar.run.Model) {
			out.Note = "This file is an image, and the model you run on cannot look at images: say so plainly, and give its name, type, size and link."
			return out, nil
		}
		out.Note = "Open this copy with your file-reading tool to look at the image."
	case textMIME(f.MIME):
		out.Note = "Read this copy with your file-reading tool, as text (HTML is never rendered). For a long file, read a page at a time with offset and limit."
	default:
		out.Note = fmt.Sprintf("This file (%s) cannot be opened: only text and images can. Say so plainly, and give its name, type, size and link.", f.MIME)
		return out, nil
	}
	rel := filepath.Join(openedFilesDir, fmt.Sprint(t.ID), f.ID+"-"+unsafeName.ReplaceAllString(f.Name, "_"))
	if err := o.copyToClone(ar.workdir, rel, o.ArtifactPath(f.ID)); err != nil {
		return OpenedFile{}, fmt.Errorf("copy %s into your clone: %w", f.Name, err)
	}
	out.Path = filepath.Join(ar.workdir, rel)
	return out, nil
}

// copyToClone copies src to rel in the agent-writable clone at workdir,
// through an os.Root so a planted symlink is replaced, not followed, and
// makes sure .ship/ is git-ignored there.
func (o *Orchestrator) copyToClone(workdir, rel, src string) error {
	root, err := os.OpenRoot(workdir)
	if err != nil {
		return err
	}
	defer root.Close()
	// A project may track its own .ship/.gitignore; never dirty it.
	ignore := filepath.Join(".ship", ".gitignore")
	if _, err := root.Lstat(ignore); errors.Is(err, fs.ErrNotExist) {
		if err := writeNew(root, ignore, []byte("*\n")); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	return copyImage(root, rel, src)
}
