//go:build dev

package web

import (
	"net/http"

	"github.com/uppertoe/vps-app-kit/access"
	"github.com/uppertoe/vps-app-kit/router"
)

// devRoutes adds /elements, which shows every element in app.css. Only a
// binary built with -tags dev (make run) has it.
func (s *Server) devRoutes(rt *router.Router) {
	rt.HandleFunc("GET /elements", access.Public("every element in app.css, in development only"), func(w http.ResponseWriter, r *http.Request) {
		s.render(w, r, http.StatusOK, "elements.html", "Elements", nil)
	})
}
