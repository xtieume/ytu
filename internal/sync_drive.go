package internal

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	driveAPI      = "https://www.googleapis.com/drive/v3/"
	driveUploads  = "https://www.googleapis.com/upload/drive/v3/"
	driveTokenURL = "https://oauth2.googleapis.com/token"
	driveAuthURL  = "https://accounts.google.com/o/oauth2/v2/auth"
	driveRevoke   = "https://oauth2.googleapis.com/revoke"
	driveScope    = "https://www.googleapis.com/auth/drive.file"
	driveMIME     = "application/vnd.google-apps.folder"
)

var googleID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,150}$`)

type driveCredentials struct {
	Access  string    `json:"access"`
	Refresh string    `json:"refresh"`
	Expiry  time.Time `json:"expiry"`
	Folder  string    `json:"folder"`
}

type driveTokenResponse struct {
	Access  string `json:"access_token"`
	Refresh string `json:"refresh_token"`
	Expires int    `json:"expires_in"`
	Code    string `json:"error"`
}

type driveAccount struct {
	Connected bool   `json:"connected"`
	Expired   bool   `json:"expired"`
	Name      string `json:"name,omitempty"`
	Email     string `json:"email,omitempty"`
	Photo     string `json:"photo,omitempty"`
}

type driveState struct {
	Configured bool
	Connected  bool
	Expired    bool
}

type syncDrive struct {
	mu           sync.Mutex
	client       *http.Client
	clientID     string
	secret       string
	redirect     string
	folder       string
	file         string
	aead         cipher.AEAD
	token        driveCredentials
	expired      bool
	pendingState map[string]time.Time
	owner        driveAccount
	folders      map[string]string // Folder IDs found by the active run, by parent and name.
	ownerToken   string            // Refresh token that owner was read with.
}

func newSyncDrive(dataDir string) (*syncDrive, error) {
	drive := &syncDrive{
		client: &http.Client{Timeout: 20 * time.Minute, CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			// Tokens may only be sent to the endpoints selected below.
			return http.ErrUseLastResponse
		}},
		clientID: os.Getenv("YTU_DRIVE_CLIENT_ID"), secret: os.Getenv("YTU_DRIVE_CLIENT_SECRET"),
		redirect: os.Getenv("YTU_DRIVE_REDIRECT_URL"), folder: os.Getenv("YTU_DRIVE_FOLDER_ID"),
		file: filepath.Join(dataDir, "drive-sync-token.enc"), pendingState: make(map[string]time.Time),
	}
	encoded := os.Getenv("YTU_DRIVE_TOKEN_KEY")
	if drive.clientID == "" && drive.secret == "" && drive.redirect == "" && encoded == "" {
		return drive, nil
	}
	missing := drive.clientID == "" || drive.secret == "" || drive.redirect == "" || encoded == ""
	key, err := base64.StdEncoding.DecodeString(encoded)
	if missing || err != nil || len(key) != 32 {
		return nil, errors.New("Drive needs YTU_DRIVE_CLIENT_ID, YTU_DRIVE_CLIENT_SECRET, YTU_DRIVE_REDIRECT_URL and a base64 32-byte YTU_DRIVE_TOKEN_KEY")
	}
	redirect, err := url.Parse(drive.redirect)
	if err != nil || redirect.Host == "" || redirect.User != nil || redirect.Path != "/api/google/callback" ||
		redirect.Fragment != "" || redirect.RawQuery != "" || redirect.Scheme != "https" &&
		!(redirect.Scheme == "http" && (redirect.Hostname() == "localhost" || redirect.Hostname() == "127.0.0.1")) {
		return nil, errors.New("YTU_DRIVE_REDIRECT_URL must be the HTTPS /api/google/callback URL (localhost may use HTTP)")
	}
	if drive.folder != "" && !googleID.MatchString(drive.folder) {
		return nil, errors.New("YTU_DRIVE_FOLDER_ID is invalid")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	drive.aead, err = cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(drive.file)
	if errors.Is(err, os.ErrNotExist) {
		return drive, nil
	}
	if err != nil {
		return nil, err
	}
	if len(data) < drive.aead.NonceSize() {
		return nil, errors.New("cannot read encrypted Drive credentials")
	}
	content, err := drive.aead.Open(nil, data[:drive.aead.NonceSize()], data[drive.aead.NonceSize():], []byte(drive.clientID))
	if err != nil || json.Unmarshal(content, &drive.token) != nil {
		return nil, errors.New("cannot read encrypted Drive credentials")
	}
	return drive, nil
}

func (d *syncDrive) status() driveState {
	d.mu.Lock()
	defer d.mu.Unlock()
	return driveState{Configured: d.aead != nil, Connected: d.token.Access != "" && !d.expired, Expired: d.expired}
}

// account names the signed-in Google user. It asks Google once per sign-in.
func (d *syncDrive) account(ctx context.Context) (driveAccount, error) {
	if state := d.status(); !state.Connected {
		return driveAccount{Expired: state.Expired}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if _, err := d.access(ctx); err != nil { // Notices an expired sign-in.
		if d.status().Expired {
			return driveAccount{Expired: true}, nil
		}
		return driveAccount{}, err
	}
	d.mu.Lock()
	refresh, owner, known := d.token.Refresh, d.owner, d.token.Refresh != "" && d.ownerToken == d.token.Refresh
	d.mu.Unlock()
	if known {
		return owner, nil
	}
	var about struct {
		User struct {
			Name  string `json:"displayName"`
			Email string `json:"emailAddress"`
			Photo string `json:"photoLink"`
		} `json:"user"`
	}
	if err := d.json(ctx, http.MethodGet, driveAPI+"about?fields=user(displayName,emailAddress,photoLink)", nil, &about); err != nil {
		return driveAccount{}, err
	}
	owner = driveAccount{Connected: true, Name: about.User.Name, Email: about.User.Email, Photo: about.User.Photo}
	d.mu.Lock()
	d.owner, d.ownerToken = owner, refresh
	d.mu.Unlock()
	return owner, nil
}

func (d *syncDrive) persist(token driveCredentials) error {
	data, err := json.Marshal(token)
	if err != nil {
		return err
	}
	nonce := make([]byte, d.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	encrypted := d.aead.Seal(nonce, nonce, data, []byte(d.clientID))
	staged, err := os.CreateTemp(filepath.Dir(d.file), ".drive-token-*")
	if err != nil {
		return err
	}
	defer os.Remove(staged.Name())
	_, err = staged.Write(encrypted)
	if closeErr := staged.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(staged.Name(), d.file)
}

func (d *syncDrive) tokenRequest(ctx context.Context, values url.Values) (driveTokenResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	values.Set("client_id", d.clientID)
	values.Set("client_secret", d.secret)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, driveTokenURL, strings.NewReader(values.Encode()))
	if err != nil {
		return driveTokenResponse{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := d.client.Do(req)
	if err != nil {
		return driveTokenResponse{}, syncErr(503, "drive_network", true)
	}
	defer res.Body.Close()
	var result driveTokenResponse
	if err := json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&result); err != nil {
		return result, syncErr(503, "drive_network", true)
	}
	if result.Code == "invalid_grant" {
		return result, syncErr(401, "drive_expired", false)
	}
	if res.StatusCode != 200 || result.Access == "" || result.Expires <= 0 {
		return result, syncErr(503, "drive_network", true)
	}
	return result, nil
}

func (d *syncDrive) login(ctx context.Context, code string) error {
	res, err := d.tokenRequest(ctx, url.Values{
		"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {d.redirect},
	})
	if err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if res.Refresh == "" {
		return syncErr(409, "drive_refresh_missing", false)
	}
	token := driveCredentials{Access: res.Access, Refresh: res.Refresh, Expiry: time.Now().Add(time.Duration(res.Expires) * time.Second), Folder: d.folder}
	if err := d.persist(token); err != nil {
		return err
	}
	d.token, d.expired = token, false
	return nil
}

func (d *syncDrive) access(ctx context.Context) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.aead == nil {
		return "", syncErr(503, "drive_not_configured", false)
	}
	if d.expired {
		return "", syncErr(401, "drive_expired", false)
	}
	if d.token.Access == "" {
		return "", syncErr(401, "drive_login", false)
	}
	if time.Until(d.token.Expiry) > 30*time.Second {
		return d.token.Access, nil
	}
	res, err := d.tokenRequest(ctx, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {d.token.Refresh}})
	if err != nil {
		if res.Code == "invalid_grant" {
			d.expired = true
		}
		return "", err
	}
	token := d.token
	token.Access, token.Expiry = res.Access, time.Now().Add(time.Duration(res.Expires)*time.Second)
	if res.Refresh != "" {
		token.Refresh = res.Refresh
	}
	if err := d.persist(token); err != nil {
		return "", err
	}
	d.token = token
	return token.Access, nil
}

func driveError(status int) error {
	switch status {
	case http.StatusUnauthorized:
		return syncErr(401, "drive_expired", false)
	case http.StatusForbidden:
		return syncErr(403, "drive_permission", false)
	case http.StatusNotFound:
		return syncErr(404, "drive_missing", false)
	case http.StatusTooManyRequests:
		return syncErr(429, "drive_rate_limit", true)
	default:
		return syncErr(503, "drive_network", true)
	}
}

func (d *syncDrive) request(ctx context.Context, method, endpoint string, body io.Reader, length int64, headers map[string]string) (*http.Response, error) {
	token, err := d.access(ctx)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	if body != nil && length >= 0 {
		req.ContentLength = length
	}
	res, err := d.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, syncErr(503, "drive_network", true)
	}
	if res.StatusCode >= 200 && res.StatusCode < 300 {
		return res, nil
	}
	defer res.Body.Close()
	if res.StatusCode == 401 {
		d.mu.Lock()
		d.token.Expiry = time.Time{}
		d.mu.Unlock()
	}
	if res.StatusCode == 403 {
		var response struct {
			Error struct {
				Errors []struct {
					Reason string `json:"reason"`
				} `json:"errors"`
			} `json:"error"`
		}
		_ = json.NewDecoder(io.LimitReader(res.Body, 128<<10)).Decode(&response)
		for _, failure := range response.Error.Errors {
			switch failure.Reason {
			case "rateLimitExceeded", "userRateLimitExceeded":
				return nil, syncErr(429, "drive_rate_limit", true)
			case "storageQuotaExceeded":
				return nil, syncErr(409, "sync_remote_space", false)
			}
		}
	}
	return nil, driveError(res.StatusCode)
}

func (d *syncDrive) json(ctx context.Context, method, endpoint string, value, dest any) error {
	var reader io.Reader
	length := int64(-1)
	headers := map[string]string{}
	if value != nil {
		data, err := json.Marshal(value)
		if err != nil {
			return err
		}
		reader, length = bytes.NewReader(data), int64(len(data))
		headers["Content-Type"] = "application/json"
	}
	res, err := d.request(ctx, method, endpoint, reader, length, headers)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if dest == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(res.Body, 16<<20)).Decode(dest)
}

func retryDrive(ctx context.Context, action func() error) error {
	var err error
	for attempt := 0; attempt < 4; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Duration(1<<uint(attempt-1)) * time.Second):
			}
		}
		err = action()
		var failure *syncAPIError
		if !errors.As(err, &failure) || !failure.retryable {
			return err
		}
	}
	return err
}

type driveFile struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	Size       string            `json:"size"`
	Modified   time.Time         `json:"modifiedTime"`
	Properties map[string]string `json:"appProperties"`
	SHA256     string            `json:"sha256Checksum"`
	MIME       string            `json:"mimeType"`
	Parents    []string          `json:"parents"`
}

type driveList struct {
	Files      []driveFile `json:"files"`
	Next       string      `json:"nextPageToken"`
	Incomplete bool        `json:"incompleteSearch"`
}

func (d *syncDrive) list(ctx context.Context, filter, fields string) ([]driveFile, error) {
	result := make([]driveFile, 0)
	query := url.Values{"q": {filter}, "fields": {"nextPageToken,incompleteSearch,files(" + fields + ")"}, "pageSize": {"1000"}}
	for page := 0; page < 40; page++ {
		var found driveList
		if err := retryDrive(ctx, func() error {
			return d.json(ctx, http.MethodGet, driveAPI+"files?"+query.Encode(), nil, &found)
		}); err != nil {
			return nil, err
		}
		if found.Incomplete {
			return nil, syncErr(503, "drive_inventory_partial", true)
		}
		result = append(result, found.Files...)
		if found.Next == "" {
			return result, nil
		}
		query.Set("pageToken", found.Next)
	}
	return nil, syncErr(400, "sync_inventory_too_large", false)
}

func (d *syncDrive) ensureFolder(ctx context.Context) (string, error) {
	d.mu.Lock()
	folder := d.token.Folder
	d.mu.Unlock()
	if folder != "" {
		return folder, nil
	}
	found, err := d.list(ctx, "trashed=false and name='ytu' and mimeType='"+driveMIME+"' and appProperties has { key='ytuSyncFolder' and value='true' }", "id,name")
	if err != nil {
		return "", err
	}
	if len(found) > 0 {
		folder = found[0].ID
	} else {
		var created driveFile
		err := d.json(ctx, http.MethodPost, driveAPI+"files?fields=id", map[string]any{
			"name": "ytu", "mimeType": driveMIME, "appProperties": map[string]string{"ytuSyncFolder": "true"},
		}, &created)
		if err != nil {
			return "", err
		}
		folder = created.ID
	}
	if !googleID.MatchString(folder) {
		return "", syncErr(503, "drive_network", true)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.token.Access == "" {
		return "", syncErr(401, "drive_login", false)
	}
	token := d.token
	token.Folder = folder
	if err := d.persist(token); err != nil {
		return "", err
	}
	d.token = token
	return folder, nil
}

func (d *syncDrive) inventory(ctx context.Context) ([]SyncVersion, SyncCapacity, string, error) {
	if _, err := d.access(ctx); err != nil {
		return nil, SyncCapacity{}, "", err
	}
	folder, err := d.ensureFolder(ctx)
	if err != nil {
		return nil, SyncCapacity{}, "", err
	}
	// A deleted or inaccessible folder must never be mistaken for an empty folder.
	var directory struct {
		Name    string `json:"name"`
		MIME    string `json:"mimeType"`
		Trashed bool   `json:"trashed"`
	}
	if err := retryDrive(ctx, func() error {
		return d.json(ctx, http.MethodGet, driveAPI+"files/"+folder+"?fields=name,mimeType,trashed", nil, &directory)
	}); err != nil {
		return nil, SyncCapacity{}, "", err
	}
	if directory.Trashed || directory.MIME != driveMIME {
		return nil, SyncCapacity{}, "", syncErr(404, "drive_missing", false)
	}
	files, err := d.files(ctx, folder)
	if err != nil {
		return nil, SyncCapacity{}, "", err
	}
	versions := make([]SyncVersion, 0, len(files))
	for _, f := range files {
		format := syncFileType(f.Name)
		size, _ := strconv.ParseInt(f.Size, 10, 64)
		if format == "" || !validSyncFile(f.Name) || size <= 0 || !googleID.MatchString(f.ID) {
			continue
		}
		title := f.Properties["title"]
		if title == "" {
			title = strings.TrimSuffix(filepath.Base(f.Name), filepath.Ext(f.Name))
		}
		seconds, _ := strconv.ParseFloat(f.Properties["seconds"], 64)
		kbps, _ := strconv.Atoi(f.Properties["kbps"])
		digest := f.SHA256
		if digest == "" {
			digest = f.Properties["sha256"]
		}
		versions = append(versions, SyncVersion{
			File: f.Name, ID: f.ID, VideoID: f.Properties["videoId"], Title: title,
			Artist: f.Properties["artist"], Seconds: seconds, Type: format, Quality: f.Properties["quality"],
			Kbps: kbps, Bytes: size, Digest: digest, Stamp: f.Modified.UTC().Format(time.RFC3339Nano),
		})
	}
	var quota struct {
		Storage struct {
			Limit string `json:"limit"`
			Usage string `json:"usage"`
		} `json:"storageQuota"`
	}
	space := SyncCapacity{}
	if err := d.json(ctx, http.MethodGet, driveAPI+"about?fields=storageQuota(limit,usage)", nil, &quota); err == nil {
		limit, limitErr := strconv.ParseInt(quota.Storage.Limit, 10, 64)
		used, usageErr := strconv.ParseInt(quota.Storage.Usage, 10, 64)
		if limitErr == nil && usageErr == nil && limit > 0 {
			space = SyncCapacity{Total: limit, Free: max(limit-used, 0), Known: true}
		}
	}
	return versions, space, "Google Drive / " + directory.Name, nil
}

// files lists every folder below top. Names in the result are paths from top.
func (d *syncDrive) files(ctx context.Context, top string) ([]driveFile, error) {
	var files []driveFile
	folders := []driveFile{{ID: top}}
	seen := map[string]bool{top: true}
	for len(folders) > 0 {
		folder := folders[0]
		folders = folders[1:]
		found, err := d.list(ctx, "'"+folder.ID+"' in parents and trashed=false", "id,name,size,modifiedTime,appProperties,sha256Checksum,mimeType")
		if err != nil {
			return nil, err
		}
		for _, file := range found {
			// Drive allows a slash in a name; it would look like another folder.
			if strings.Contains(file.Name, "/") {
				continue
			}
			isFolder := file.MIME == driveMIME
			hidden := isFolder && hiddenFolder(file.Name)
			file.Name = path.Join(folder.Name, file.Name)
			if !isFolder {
				files = append(files, file)
			} else if !hidden && !seen[file.ID] && googleID.MatchString(file.ID) {
				seen[file.ID] = true
				folders = append(folders, file)
			}
		}
	}
	return files, nil
}

// folderID finds or creates each level of folder below the ytu folder.
func (d *syncDrive) folderID(ctx context.Context, folder string) (string, error) {
	parent, err := d.ensureFolder(ctx)
	if err != nil || folder == "" {
		return parent, err
	}
	for _, name := range strings.Split(folder, "/") {
		// A new folder can take a while to show up in Drive's listing.
		key := parent + "/" + folderKey(name)
		if known := d.folders[key]; known != "" {
			parent = known
			continue
		}
		found, err := d.list(ctx, "'"+parent+"' in parents and trashed=false and mimeType='"+driveMIME+"'", "id,name")
		if err != nil {
			return "", err
		}
		next := driveFile{}
		for _, item := range found {
			if item.Name == name || next.ID == "" && folderKey(item.Name) == folderKey(name) {
				next = item
			}
		}
		if next.ID == "" {
			if err := d.json(ctx, http.MethodPost, driveAPI+"files?fields=id", map[string]any{
				"name": name, "mimeType": driveMIME, "parents": []string{parent},
			}, &next); err != nil {
				return "", err
			}
		}
		if !googleID.MatchString(next.ID) {
			return "", syncErr(503, "drive_network", true)
		}
		d.folders[key] = next.ID
		parent = next.ID
	}
	return parent, nil
}

// relocation is the query that puts row.Right into the folder of row.RightTo.
func (d *syncDrive) relocation(ctx context.Context, row SyncPlanItem, parents []string) (url.Values, error) {
	query := url.Values{}
	if musicFolder(row.RightTo) == musicFolder(row.Right.File) {
		return query, nil
	}
	folder, err := d.folderID(ctx, musicFolder(row.RightTo))
	if err != nil {
		return nil, err
	}
	query.Set("addParents", folder)
	if len(parents) > 0 {
		query.Set("removeParents", strings.Join(parents, ","))
	}
	return query, nil
}

func (d *syncDrive) move(ctx context.Context, row SyncPlanItem) error {
	return retryDrive(ctx, func() error {
		parents, err := d.checkVersion(ctx, *row.Right)
		if err != nil {
			return err
		}
		query, err := d.relocation(ctx, row, parents)
		if err != nil {
			return err
		}
		query.Set("fields", "id")
		return d.json(ctx, http.MethodPatch, driveAPI+"files/"+row.Right.ID+"?"+query.Encode(), map[string]string{"name": path.Base(row.RightTo)}, nil)
	})
}

func (d *syncDrive) checkVersion(ctx context.Context, source SyncVersion) ([]string, error) {
	if !googleID.MatchString(source.ID) {
		return nil, syncErr(400, "sync_item_invalid", false)
	}
	var file struct {
		driveFile
		Trashed bool `json:"trashed"`
	}
	if err := d.json(ctx, http.MethodGet, driveAPI+"files/"+source.ID+"?fields=id,name,size,modifiedTime,trashed,sha256Checksum,parents", nil, &file); err != nil {
		return nil, err
	}
	if file.Trashed || file.Name != path.Base(source.File) || file.Size != strconv.FormatInt(source.Bytes, 10) ||
		file.Modified.UTC().Format(time.RFC3339Nano) != source.Stamp || file.SHA256 != "" && source.Digest != "" && file.SHA256 != source.Digest {
		return nil, syncErr(409, "sync_changed", true)
	}
	return file.Parents, nil
}

func (d *syncDrive) fetch(ctx context.Context, row SyncPlanItem, run *syncRun, service *SyncService) error {
	return retryDrive(ctx, func() error {
		if _, err := d.checkVersion(ctx, *row.Right); err != nil {
			return err
		}
		res, err := d.request(ctx, http.MethodGet, driveAPI+"files/"+row.Right.ID+"?alt=media", nil, -1, nil)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		return service.receive(ctx, run.dir, row, res.Body)
	})
}

// Drive limits the size of a file property.
const driveTextBytes = 100

func driveProperty(value string, length int) string {
	// Drive limits each private property to 124 UTF-8 bytes including its key.
	for len(value) > length {
		_, size := utf8.DecodeLastRuneInString(value)
		value = value[:len(value)-size]
	}
	return value
}

func (d *syncDrive) upload(ctx context.Context, row SyncPlanItem, directory string) error {
	source := *row.Left
	file, err := openSyncSource(directory, source)
	if err != nil {
		return err
	}
	defer file.Close()

	contentType := "application/octet-stream"
	if source.Type == "mp4" || source.Type == "webm" {
		contentType = "video/" + source.Type
	} else if value := audioTypes["."+source.Type]; value != "" {
		contentType = value
	}
	props := map[string]string{
		"videoId": source.VideoID, "title": driveProperty(source.Title, driveTextBytes), "artist": driveProperty(source.Artist, driveTextBytes),
		"seconds": strconv.FormatFloat(source.Seconds, 'f', -1, 64), "quality": source.Quality,
		"kbps": strconv.Itoa(source.Kbps), "sha256": source.Digest,
	}
	values := map[string]any{"name": path.Base(row.RightTo), "mimeType": contentType, "appProperties": props}
	method, endpoint := http.MethodPost, driveUploads+"files"
	query := url.Values{}
	if row.Right != nil && row.Action == "toRight" {
		parents, err := d.checkVersion(ctx, *row.Right)
		if err != nil {
			return err
		}
		if query, err = d.relocation(ctx, row, parents); err != nil {
			return err
		}
		method, endpoint = http.MethodPatch, driveUploads+"files/"+row.Right.ID
	} else {
		folder, err := d.folderID(ctx, musicFolder(row.RightTo))
		if err != nil {
			return err
		}
		values["parents"] = []string{folder}
		var ids struct {
			IDs []string `json:"ids"`
		}
		if err := d.json(ctx, http.MethodGet, driveAPI+"files/generateIds?count=1&space=drive", nil, &ids); err != nil {
			return err
		}
		if len(ids.IDs) != 1 || !googleID.MatchString(ids.IDs[0]) {
			return syncErr(503, "drive_network", true)
		}
		values["id"] = ids.IDs[0]
	}
	payload, err := json.Marshal(values)
	if err != nil {
		return err
	}
	query.Set("uploadType", "resumable")
	started, err := d.request(ctx, method, endpoint+"?"+query.Encode(), bytes.NewReader(payload), int64(len(payload)), map[string]string{
		"Content-Type": "application/json", "X-Upload-Content-Type": contentType,
		"X-Upload-Content-Length": strconv.FormatInt(source.Bytes, 10),
	})
	if err != nil {
		return err
	}
	started.Body.Close()
	endpoint = started.Header.Get("Location")
	target, err := url.Parse(endpoint)
	if err != nil || target.Scheme != "https" || target.Host != "www.googleapis.com" ||
		target.User != nil || !strings.HasPrefix(target.Path, "/upload/drive/v3/") {
		return syncErr(503, "drive_network", true)
	}
	return retryDrive(ctx, func() error {
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			return err
		}
		result, err := d.request(ctx, http.MethodPut, endpoint, syncContextReader{ctx, file}, source.Bytes,
			map[string]string{"Content-Type": contentType})
		if err != nil {
			return err
		}
		result.Body.Close()
		return nil
	})
}

func (d *syncDrive) trash(ctx context.Context, row SyncPlanItem) error {
	return retryDrive(ctx, func() error {
		if _, err := d.checkVersion(ctx, *row.Right); err != nil {
			return err
		}
		return d.json(ctx, http.MethodPatch, driveAPI+"files/"+row.Right.ID, map[string]bool{"trashed": true}, nil)
	})
}

func (s *SyncService) runDrive(ctx context.Context, run *syncRun) {
	items := make([]SyncPlanItem, 0, run.status.Total)
	for _, row := range run.plan.Items {
		if row.Action != "skip" && row.Action != "deleteLeft" && row.Action != "deleteRight" {
			items = append(items, row)
		}
	}
	for _, row := range run.plan.Items {
		if row.Action == "deleteLeft" || row.Action == "deleteRight" {
			items = append(items, row)
		}
	}
	s.drive.folders = make(map[string]string) // Only the one active run uses it.
	failedCopies := false
	state := "done"
	for _, row := range items {
		if ctx.Err() != nil {
			state = "stopped"
			break
		}
		s.mu.Lock()
		run.status.Current = syncRowTitle(row)
		s.mu.Unlock()
		err := s.runDriveRow(ctx, run, row, failedCopies)
		s.mu.Lock()
		if err != nil {
			run.status.Failed = append(run.status.Failed, syncRowTitle(row))
			var detail *syncAPIError
			if errors.As(err, &detail) {
				run.status.Code = detail.code
			} else {
				run.status.Code = "sync_io"
			}
			if row.Action != "deleteLeft" && row.Action != "deleteRight" {
				failedCopies = true
			}
		}
		run.status.Completed++
		s.mu.Unlock()
	}
	s.mu.Lock()
	if ctx.Err() != nil {
		state = "stopped"
	}
	s.finishLocked(run, state)
	s.mu.Unlock()
}

func syncRowTitle(row SyncPlanItem) string {
	if row.Left != nil {
		return row.Left.Title
	}
	return row.Right.Title
}

func (s *SyncService) runDriveRow(ctx context.Context, run *syncRun, row SyncPlanItem, failedCopies bool) error {
	switch row.Action {
	case "toRight", "keepOnRight":
		return s.drive.upload(ctx, row, run.dir)
	case "toLeft", "keepOnLeft":
		return s.drive.fetch(ctx, row, run, s)
	case "both":
		if err := s.drive.fetch(ctx, row, run, s); err != nil {
			return err
		}
		return s.drive.upload(ctx, row, run.dir)
	case "moveRight":
		return s.drive.move(ctx, row)
	case "moveLeft":
		return s.moveLocal(run.dir, *row.Left, row.LeftTo)
	case "deleteLeft", "deleteRight":
		if failedCopies {
			return syncErr(409, "sync_copies_incomplete", false)
		}
		if row.Action == "deleteLeft" {
			return s.deleteLocal(run.dir, *row.Left)
		}
		return s.drive.trash(ctx, row)
	default:
		return errors.New("unknown sync action")
	}
}

func (s *SyncService) handleDriveLogin(w http.ResponseWriter, r *http.Request) {
	d := s.drive
	if !d.status().Configured {
		writeSyncError(w, syncErr(503, "drive_not_configured", false))
		return
	}
	state := randomSyncID()
	d.mu.Lock()
	for pending, expiry := range d.pendingState {
		if time.Now().After(expiry) {
			delete(d.pendingState, pending)
		}
	}
	if len(d.pendingState) >= 64 {
		d.mu.Unlock()
		writeSyncError(w, syncErr(429, "drive_rate_limit", true))
		return
	}
	d.pendingState[state] = time.Now().Add(10 * time.Minute)
	d.mu.Unlock()
	http.SetCookie(w, &http.Cookie{
		Name: "ytu_drive_state", Value: state, Path: "/api/google/callback", MaxAge: 600,
		HttpOnly: true, Secure: strings.HasPrefix(d.redirect, "https:"), SameSite: http.SameSiteLaxMode,
	})
	query := url.Values{
		"response_type": {"code"}, "client_id": {d.clientID}, "redirect_uri": {d.redirect},
		"scope": {driveScope}, "state": {state}, "access_type": {"offline"}, "prompt": {"consent"},
	}
	http.Redirect(w, r, driveAuthURL+"?"+query.Encode(), http.StatusFound)
}

func (s *SyncService) handleDriveCallback(w http.ResponseWriter, r *http.Request) {
	d := s.drive
	cookie, err := r.Cookie("ytu_drive_state")
	state := r.URL.Query().Get("state")
	if err != nil || state == "" || subtle.ConstantTimeCompare([]byte(state), []byte(cookie.Value)) != 1 {
		http.Error(w, "Phiên đăng nhập không hợp lệ. Hãy mở lại từ ytu.", http.StatusBadRequest)
		return
	}
	d.mu.Lock()
	expiry := d.pendingState[state]
	delete(d.pendingState, state)
	d.mu.Unlock()
	http.SetCookie(w, &http.Cookie{
		Name: "ytu_drive_state", Path: "/api/google/callback", MaxAge: -1,
		HttpOnly: true, Secure: strings.HasPrefix(d.redirect, "https:"), SameSite: http.SameSiteLaxMode,
	})
	if time.Now().After(expiry) {
		http.Error(w, "Phiên đăng nhập đã hết hạn. Hãy mở lại từ ytu.", http.StatusBadRequest)
		return
	}
	result := "Đã hủy kết nối Google Drive."
	status := http.StatusOK
	if code := r.URL.Query().Get("code"); code != "" {
		if err := d.login(r.Context(), code); err != nil {
			result, status = "Không kết nối được Google Drive. Hãy thử lại từ ytu.", http.StatusServiceUnavailable
		} else {
			result = "Đã kết nối Google Drive. Có thể đóng cửa sổ này và quay lại ytu."
		}
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	fmt.Fprintln(w, result)
}

func (s *SyncService) handleDriveLogout(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if run := s.activeLocked(); run != nil && run.status.Target == "drive" {
		writeSyncError(w, syncErr(409, "sync_running", false))
		return
	}
	d := s.drive
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.token.Refresh == "" {
		writeJSON(w, 200, map[string]bool{"ok": true})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	data := url.Values{"token": {d.token.Refresh}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, driveRevoke, strings.NewReader(data.Encode()))
	if err != nil {
		writeSyncError(w, err)
		return
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := d.client.Do(req)
	if err != nil {
		writeSyncError(w, syncErr(503, "drive_network", true))
		return
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		var result struct{ Error string }
		_ = json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&result)
		if res.StatusCode != 400 || result.Error != "invalid_token" {
			writeSyncError(w, driveError(res.StatusCode))
			return
		}
	}
	if err := os.Remove(d.file); err != nil && !errors.Is(err, os.ErrNotExist) {
		writeSyncError(w, err)
		return
	}
	d.token, d.expired = driveCredentials{}, false
	writeJSON(w, 200, map[string]bool{"ok": true})
}
