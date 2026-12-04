package api_v1

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/go-shiori/shiori/internal/http/middleware"
	"github.com/go-shiori/shiori/internal/http/response"
	"github.com/go-shiori/shiori/internal/model"
)

// folderPayload is the request body used to create, rename or move a folder.
type folderPayload struct {
	Name     string `json:"name"`
	ParentID int    `json:"parentId"`
}

// moveBookmarkFolderPayload is the request body used to assign a bookmark
// to a folder. A folderId of 0 moves the bookmark back to the root.
type moveBookmarkFolderPayload struct {
	FolderID int `json:"folderId"`
}

// deleteFolderPayload is the request body used to delete a folder. The
// strategy is mandatory so callers have to state explicitly what happens to
// the bookmarks stored in the deleted subtree.
type deleteFolderPayload struct {
	Strategy      string `json:"strategy"`
	DestinationID int    `json:"destinationId"`
}

func currentUserID(c model.WebContext) model.DBID {
	return c.GetAccount().ID
}

// @Summary		List folders
// @Description	List the folders of the logged in user. Use parentId to list only the children of a folder (0 lists the root); omit it to get the whole tree.
// @Tags			Folders
// @Security		ApiKeyAuth
// @Produce		json
// @Param			parentId	query		integer	false	"Parent folder ID, 0 for root"
// @Success		200			{array}		model.FolderDTO
// @Failure		401			{object}	nil	"Authentication required"
// @Failure		500			{object}	nil	"Internal server error"
// @Router			/api/v1/folders [get]
func HandleListFolders(deps model.Dependencies, c model.WebContext) {
	if err := middleware.RequireLoggedInUser(deps, c); err != nil {
		return
	}

	var parentID *model.DBID
	if raw := c.Request().URL.Query().Get("parentId"); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 0 {
			response.SendError(c, http.StatusBadRequest, "Invalid parent folder ID")
			return
		}
		parentID = model.Ptr(model.DBID(value))
	}

	folders, err := deps.Domains().Folders().ListFolders(c.Request().Context(), currentUserID(c), parentID)
	if err != nil {
		deps.Logger().WithError(err).Error("failed to list folders")
		response.SendInternalServerError(c)
		return
	}

	response.SendJSON(c, http.StatusOK, folders)
}

// @Summary		Get folder
// @Description	Get a folder by ID
// @Tags			Folders
// @Security		ApiKeyAuth
// @Produce		json
// @Param			id	path		int	true	"Folder ID"
// @Success		200	{object}	model.FolderDTO
// @Failure		401	{object}	nil	"Authentication required"
// @Failure		404	{object}	nil	"Folder not found"
// @Router			/api/v1/folders/{id} [get]
func HandleGetFolder(deps model.Dependencies, c model.WebContext) {
	if err := middleware.RequireLoggedInUser(deps, c); err != nil {
		return
	}

	folderID, err := parseFolderID(c)
	if err != nil {
		response.SendError(c, http.StatusBadRequest, "Invalid folder ID")
		return
	}

	folder, err := deps.Domains().Folders().GetFolder(c.Request().Context(), currentUserID(c), folderID)
	if err != nil {
		if errors.Is(err, model.ErrFolderNotFound) {
			response.NotFound(c)
			return
		}
		deps.Logger().WithError(err).Error("failed to get folder")
		response.SendInternalServerError(c)
		return
	}

	response.SendJSON(c, http.StatusOK, folder)
}

// @Summary		Create folder
// @Description	Create a new nested folder for the logged in user
// @Tags			Folders
// @Security		ApiKeyAuth
// @Accept			json
// @Produce		json
// @Param			folder	body		folderPayload	true	"Folder data"
// @Success		201		{object}	model.Folder
// @Failure		400		{object}	nil	"Invalid request"
// @Failure		401		{object}	nil	"Authentication required"
// @Router			/api/v1/folders [post]
func HandleCreateFolder(deps model.Dependencies, c model.WebContext) {
	if err := middleware.RequireLoggedInUser(deps, c); err != nil {
		return
	}

	var payload folderPayload
	if err := json.NewDecoder(c.Request().Body).Decode(&payload); err != nil {
		response.SendError(c, http.StatusBadRequest, "Invalid request body")
		return
	}
	if payload.Name == "" {
		response.SendError(c, http.StatusBadRequest, "Folder name is required")
		return
	}

	folder, err := deps.Domains().Folders().CreateFolder(c.Request().Context(), model.Folder{
		UserID:   currentUserID(c),
		ParentID: model.DBID(payload.ParentID),
		Name:     payload.Name,
	})
	if err != nil {
		handleFolderError(deps, c, err)
		return
	}

	response.SendJSON(c, http.StatusCreated, folder)
}

// @Summary		Update folder
// @Description	Rename and/or move a folder
// @Tags			Folders
// @Security		ApiKeyAuth
// @Accept			json
// @Produce		json
// @Param			id		path		int				true	"Folder ID"
// @Param			folder	body		folderPayload	true	"Folder data"
// @Success		200		{object}	model.Folder
// @Failure		400		{object}	nil	"Invalid request"
// @Failure		401		{object}	nil	"Authentication required"
// @Failure		404		{object}	nil	"Folder not found"
// @Router			/api/v1/folders/{id} [put]
func HandleUpdateFolder(deps model.Dependencies, c model.WebContext) {
	if err := middleware.RequireLoggedInUser(deps, c); err != nil {
		return
	}

	folderID, err := parseFolderID(c)
	if err != nil {
		response.SendError(c, http.StatusBadRequest, "Invalid folder ID")
		return
	}

	var payload folderPayload
	if err := json.NewDecoder(c.Request().Body).Decode(&payload); err != nil {
		response.SendError(c, http.StatusBadRequest, "Invalid request body")
		return
	}
	if payload.Name == "" {
		response.SendError(c, http.StatusBadRequest, "Folder name is required")
		return
	}

	folder, err := deps.Domains().Folders().UpdateFolder(c.Request().Context(), currentUserID(c), model.Folder{
		ID:       folderID,
		ParentID: model.DBID(payload.ParentID),
		Name:     payload.Name,
	})
	if err != nil {
		handleFolderError(deps, c, err)
		return
	}

	response.SendJSON(c, http.StatusOK, folder)
}

// @Summary		Delete folder
// @Description	Delete a folder. The strategy defines what happens to its bookmarks: "keep" moves them to the root, "move" moves them to destinationId, "recursive" deletes them together with the folder.
// @Tags			Folders
// @Security		ApiKeyAuth
// @Accept			json
// @Param			id			path		int						true	"Folder ID"
// @Param			payload	body		deleteFolderPayload	true	"Deletion strategy"
// @Success		204			{object}	nil
// @Failure		400			{object}	nil	"Invalid request"
// @Failure		401			{object}	nil	"Authentication required"
// @Failure		404			{object}	nil	"Folder not found"
// @Router			/api/v1/folders/{id} [delete]
func HandleDeleteFolder(deps model.Dependencies, c model.WebContext) {
	if err := middleware.RequireLoggedInUser(deps, c); err != nil {
		return
	}

	folderID, err := parseFolderID(c)
	if err != nil {
		response.SendError(c, http.StatusBadRequest, "Invalid folder ID")
		return
	}

	var payload deleteFolderPayload
	if err := json.NewDecoder(c.Request().Body).Decode(&payload); err != nil {
		response.SendError(c, http.StatusBadRequest, "Invalid request body")
		return
	}
	if !model.IsValidFolderDeleteStrategy(payload.Strategy) {
		response.SendError(c, http.StatusBadRequest,
			"strategy must be one of: keep, move, recursive")
		return
	}
	if payload.Strategy == model.FolderDeleteStrategyMove && payload.DestinationID <= 0 {
		response.SendError(c, http.StatusBadRequest,
			"destinationId is required when using the move strategy")
		return
	}

	err = deps.Domains().Folders().DeleteFolder(
		c.Request().Context(),
		currentUserID(c),
		folderID,
		payload.Strategy,
		model.DBID(payload.DestinationID),
	)
	if err != nil {
		handleFolderError(deps, c, err)
		return
	}

	response.SendJSON(c, http.StatusNoContent, nil)
}

// @Summary		Move bookmark to folder
// @Description	Assign a bookmark to a folder. A folderId of 0 moves the bookmark back to the root.
// @Tags			Folders
// @Security		ApiKeyAuth
// @Accept			json
// @Param			id			path		int								true	"Bookmark ID"
// @Param			payload		body		moveBookmarkFolderPayload	true	"Target folder"
// @Success		200			{object}	nil
// @Failure		400			{object}	nil	"Invalid request"
// @Failure		401			{object}	nil	"Authentication required"
// @Failure		404			{object}	nil	"Bookmark or folder not found"
// @Router			/api/v1/bookmarks/{id}/folder [put]
func HandleMoveBookmarkFolder(deps model.Dependencies, c model.WebContext) {
	if err := middleware.RequireLoggedInUser(deps, c); err != nil {
		return
	}

	bookmarkID, err := strconv.Atoi(c.Request().PathValue("id"))
	if err != nil || bookmarkID <= 0 {
		response.SendError(c, http.StatusBadRequest, "Invalid bookmark ID")
		return
	}

	var payload moveBookmarkFolderPayload
	if err := json.NewDecoder(c.Request().Body).Decode(&payload); err != nil {
		response.SendError(c, http.StatusBadRequest, "Invalid request body")
		return
	}
	if payload.FolderID < 0 {
		response.SendError(c, http.StatusBadRequest, "Invalid folder ID")
		return
	}

	err = deps.Domains().Folders().MoveBookmark(
		c.Request().Context(),
		currentUserID(c),
		bookmarkID,
		model.DBID(payload.FolderID),
	)
	if err != nil {
		handleFolderError(deps, c, err)
		return
	}

	response.SendJSON(c, http.StatusOK, nil)
}

// parseFolderID extracts and validates the folder ID path parameter.
func parseFolderID(c model.WebContext) (model.DBID, error) {
	id, err := strconv.Atoi(c.Request().PathValue("id"))
	if err != nil || id <= 0 {
		return 0, errors.New("invalid folder ID")
	}
	return model.DBID(id), nil
}

// handleFolderError maps domain errors onto the appropriate HTTP response.
func handleFolderError(deps model.Dependencies, c model.WebContext, err error) {
	switch {
	case errors.Is(err, model.ErrFolderNotFound):
		response.NotFound(c)
	case errors.Is(err, model.ErrBookmarkNotFound):
		response.SendError(c, http.StatusNotFound, "Bookmark not found")
	case errors.Is(err, model.ErrFolderCycle):
		response.SendError(c, http.StatusBadRequest, "Moving the folder would create a cycle")
	case errors.Is(err, model.ErrFolderInvalidParent):
		response.SendError(c, http.StatusBadRequest, "Parent folder not found or owned by another user")
	case errors.Is(err, model.ErrFolderInvalidName):
		response.SendError(c, http.StatusBadRequest, "Folder name is required")
	case errors.Is(err, model.ErrInvalidDeleteStrategy):
		response.SendError(c, http.StatusBadRequest, "Invalid folder deletion strategy")
	case errors.Is(err, model.ErrUnauthorized):
		response.SendError(c, http.StatusForbidden, "Access to this resource is forbidden")
	default:
		deps.Logger().WithError(err).Error("folder operation failed")
		response.SendInternalServerError(c)
	}
}
