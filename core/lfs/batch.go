package lfs

import (
	"encoding/json"
	"fmt"
	"net/http"
)

// The JSON bodies of POST .../info/lfs/objects/batch. Only the fields Vole
// reads or writes are modelled; git-lfs sends more (transfers, ref, hash_algo)
// and ignores unknown keys in the response.

type BatchRequest struct {
	Operation string   `json:"operation"`
	Transfers []string `json:"transfers,omitempty"`
	HashAlgo  string   `json:"hash_algo,omitempty"`
	Objects   []Object `json:"objects"`
}

type Object struct {
	OID  string `json:"oid"`
	Size int64  `json:"size"`
}

type BatchResponse struct {
	Transfer string           `json:"transfer,omitempty"`
	HashAlgo string           `json:"hash_algo,omitempty"`
	Objects  []ObjectResponse `json:"objects"`
}

type ObjectResponse struct {
	OID     string            `json:"oid"`
	Size    int64             `json:"size"`
	Actions map[string]Action `json:"actions,omitempty"`
	Error   *ObjectError      `json:"error,omitempty"`
}

type Action struct {
	Href      string            `json:"href"`
	Header    map[string]string `json:"header,omitempty"`
	ExpiresIn int               `json:"expires_in,omitempty"`
}

type ObjectError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// ErrorBody is the top-level error git-lfs shows the user.
type ErrorBody struct {
	Message string `json:"message"`
}

// WriteError replies with the media type git-lfs expects, so the reason reaches
// the user instead of "unexpected content type".
func WriteError(w http.ResponseWriter, status int, format string, args ...any) {
	w.Header().Set("Content-Type", MediaType)
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(ErrorBody{Message: fmt.Sprintf(format, args...)})
}
