package web

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/simtabi/probaci/src/internal/fleet"
	"github.com/simtabi/probaci/src/internal/report"
)

type imageRow struct {
	fleet.ImageState
	Label string
	Class string
	Why   string
}

// systemOption is one thing an image can be made of, for one processor.
type systemOption struct{ Value, Label, System, Processor string }

func systemOptions() []systemOption {
	var all []systemOption
	for _, s := range fleet.Systems {
		for _, p := range fleet.Processors {
			if fleet.Makes(s, p) {
				all = append(all, systemOption{s.Name + "-" + p, s.Label + " for " + p, s.Name, p})
			}
		}
	}
	return all
}

type imagesData struct {
	Err     string
	VMPal   bool // its command is here, or that of Incus, so images can be made
	Kept    bool // an image that is removed can be brought back
	Rows    []imageRow
	Work    fleet.Work
	Runners []fleet.Item
	Systems []systemOption
	Form    map[string]string
	Bad     string // why the form was refused
	Summary string
}

// imagesNow is what the page shows; it asks VMPal, but starts nothing.
func (s *Server) imagesNow(ctx context.Context) imagesData {
	bin, err := fleet.VMProgram()
	d := imagesData{VMPal: err == nil, Kept: fleet.KeepsRemoved()}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	all, err := fleet.States(ctx, bin)
	if err != nil {
		d.Err = report.Plain(err.Error())
	}
	for _, i := range all {
		r := imageRow{ImageState: i, Label: cmp.Or(i.State, "not asked"), Class: "status-secondary"}
		switch i.State {
		case "ready":
			r.Class = "status-green"
		case "outdated":
			r.Class, r.Why = "status-yellow", "This probaci has other versions: "+strings.Join(i.Newer, "; ")+"."
		case "busy":
			r.Label, r.Class, r.Why = "not shut down", "status-red", "Only a VM that is shut down can be cloned."
		case "gone":
			r.Class, r.Why = "status-red", "There is no VM of this name any more."
		case "replaced":
			r.Class, r.Why = "status-red", "The VM of this name is not the one that was readied."
		}
		d.Rows = append(d.Rows, r)
	}
	if d.Work, err = fleet.LastWork(); err != nil && d.Err == "" {
		d.Err = report.Plain(err.Error())
	}
	for _, it := range fleet.Catalog() {
		if it.Kind == "runner" {
			d.Runners = append(d.Runners, it)
		}
	}
	d.Systems = systemOptions()
	switch {
	case d.Work.Running() && len(d.Work.Steps) > 0:
		d.Summary = report.Plain(d.Work.Steps[len(d.Work.Steps)-1])
	case d.Work.Error != "":
		d.Summary = "The last change of an image failed"
	default:
		d.Summary = "No image is being worked on"
	}
	return d
}

func (s *Server) images(w http.ResponseWriter, r *http.Request) {
	form := map[string]string{"name": fleet.BaseVM, "system": "ubuntu-" + fleet.HostProcessor()}
	if _, taken, _ := fleet.FindImage(fleet.BaseVM); taken { // what cannot be read is said on the page
		form["name"] = ""
	}
	for _, it := range fleet.Catalog() {
		if it.Kind == "runner" {
			form["with-"+it.ID] = "on"
		}
	}
	s.imagesPage(w, r, http.StatusOK, "", form)
}

func (s *Server) imagesPage(w http.ResponseWriter, r *http.Request, status int, bad string, form map[string]string) {
	d := s.imagesNow(r.Context())
	d.Bad, d.Form = report.Plain(bad), form
	s.page(w, r, status, "images", "runners", "Images", d)
}

// atImages starts work that takes minutes and goes back to the page, which shows how it
// goes. The work ends with this server, and then leaves nothing half made.
func (s *Server) atImages(w http.ResponseWriter, r *http.Request, do func(context.Context, fleet.Workshop) error) {
	last, err := fleet.LastWork()
	if err == nil && last.Running() {
		s.failLink(w, r, http.StatusConflict, "Nothing was changed", report.Plain(last.Busy())+".", "/runners/images", "Back to the images")
		return
	}
	bin, err := fleet.VMProgram()
	if err != nil {
		s.failLink(w, r, http.StatusBadRequest, "Nothing was changed", fleet.NoVMs+".", "/runners/images", "Back to the images")
		return
	}
	begun, ended := make(chan struct{}, 1), make(chan error, 1)
	shop := fleet.Workshop{VMPal: bin, Say: func(string) {
		select {
		case begun <- struct{}{}:
		default:
		}
	}}
	s.live.wg.Go(func() { ended <- do(s.ctx, shop) })
	select { // what is refused at once is said here; the rest is on the page
	case <-begun:
	case err = <-ended:
	case <-time.After(10 * time.Second):
	}
	if err != nil {
		s.failLink(w, r, http.StatusBadRequest, "Nothing was changed", err.Error(), "/runners/images", "Back to the images")
		return
	}
	http.Redirect(w, r, "/runners/images", http.StatusSeeOther)
}

func (s *Server) buildImage(w http.ResponseWriter, r *http.Request) {
	known := []string{"name", "system", "languages"}
	var runners []string
	for _, it := range fleet.Catalog() {
		if it.Kind == "runner" {
			known, runners = append(known, "with-"+it.ID), append(runners, it.ID)
		}
	}
	form, ok := s.fields(w, r, known...)
	if !ok {
		return
	}
	name := strings.TrimSpace(form.Get("name"))
	var of systemOption
	bad := "Choose one of the systems."
	for _, o := range systemOptions() {
		if o.Value == form.Get("system") {
			of, bad = o, ""
		}
	}
	only := slices.DeleteFunc(slices.Clone(runners), func(id string) bool { return form.Get("with-"+id) != "on" })
	if len(only) == 0 {
		bad = "Choose at least one runner."
	}
	choice := fleet.Choice{Only: only, Languages: form.Get("languages") == "on"}
	if len(only) == len(runners) {
		choice.Only = nil // all, also those that probaci learns later
	}
	if err := errors.Join(fleet.Possible(name, of.System, of.Processor, choice), fleet.Room(of.System, of.Processor)); bad == "" && err != nil {
		bad = err.Error()
	}
	if bad != "" {
		s.imagesPage(w, r, http.StatusBadRequest, bad, formBack(form))
		return
	}
	s.atImages(w, r, func(ctx context.Context, shop fleet.Workshop) error {
		_, err := shop.Build(ctx, name, of.System, of.Processor, choice)
		return err
	})
}

func formBack(form url.Values) map[string]string {
	back := map[string]string{}
	for name := range form {
		back[name] = form.Get(name)
	}
	return back
}

func (s *Server) refreshImage(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.fields(w, r); ok {
		s.atImages(w, r, func(ctx context.Context, shop fleet.Workshop) error {
			_, err := shop.Refresh(ctx, r.PathValue("name"))
			return err
		})
	}
}

func (s *Server) removeImage(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.fields(w, r); ok {
		s.atImages(w, r, func(ctx context.Context, shop fleet.Workshop) error { return shop.Remove(ctx, r.PathValue("name")) })
	}
}
