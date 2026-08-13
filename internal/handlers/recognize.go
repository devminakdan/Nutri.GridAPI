package handlers

import (
	"io"
	"net/http"

	"github.com/danilminakov/nutrigrid-server/internal/gemini"
)

type RecognizeHandler struct {
	Gemini *gemini.Client
}

const (
	maxUploadBytes = 8 << 20 // 8 MiB — well above a phone-camera JPEG.
	imageFormField = "image"
)

// POST /v1/recognize/dish — multipart/form-data with field "image" (JPEG).
func (h *RecognizeHandler) Dish(w http.ResponseWriter, r *http.Request) {
	jpeg, ok := readImage(w, r)
	if !ok {
		return
	}
	out, err := h.Gemini.RecognizeDish(r.Context(), jpeg)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// POST /v1/recognize/label — same shape as dish.
func (h *RecognizeHandler) Label(w http.ResponseWriter, r *http.Request) {
	jpeg, ok := readImage(w, r)
	if !ok {
		return
	}
	out, err := h.Gemini.RecognizeLabel(r.Context(), jpeg)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func readImage(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes)
	if err := r.ParseMultipartForm(maxUploadBytes); err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, "image too large or unreadable")
		return nil, false
	}
	file, _, err := r.FormFile(imageFormField)
	if err != nil {
		writeError(w, http.StatusBadRequest, `missing form field "image"`)
		return nil, false
	}
	defer file.Close()
	buf, err := io.ReadAll(file)
	if err != nil {
		writeError(w, http.StatusBadRequest, "cannot read image")
		return nil, false
	}
	if len(buf) == 0 {
		writeError(w, http.StatusBadRequest, "empty image")
		return nil, false
	}
	return buf, true
}
