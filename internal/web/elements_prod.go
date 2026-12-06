//go:build !dev

package web

import "github.com/uppertoe/vps-app-kit/router"

// devRoutes adds nothing outside a development build; see elements_dev.go.
func (s *Server) devRoutes(*router.Router) {}
