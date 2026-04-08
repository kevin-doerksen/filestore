// Package filestore is a wrapper around the os.File Package. It checks on creation
// if a file can be accessed and if we have a permission to write
// to the file. On save it saves the file by writing to a temporary
// file and rename the file. This way there will always be a valid
// file on the FS.
package filestore

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/rs/zerolog"

	"github.com/kevin-doerksen/logwrapper"
)

// FileIndex of the file in the filestore list.
type FileIndex int

// File stored in the filestore list.
type File struct {
	Filepath string
	Index    FileIndex
}

// OpenFile is a wrapper around the file handles to read and write files.
type OpenFile struct {
	Err         error
	readHandle  *os.File
	writeHandle *os.File
	store       *FileStore
	index       FileIndex
}

// FileStore is the main object containing the list of defined files. Files can be added to the store
// with the filestore.Add(filename) method.
type FileStore struct {
	tempSuffix string
	files      []File
	Logger     zerolog.Logger
	mutex      sync.RWMutex
}

// ErrIndexDoesNotExist is returned if the provided index does not yet exist. This mostly happens, if the file was not added to the
// filestore.
var ErrIndexDoesNotExist = fmt.Errorf("File with provided index not found. Please add the file first")

const folderPermissions = 0755

const filePermissions = 0640

// CreateFileStore is a basic function to create a new filestore object.
func CreateFileStore(logger zerolog.Logger) (*FileStore, error) {
	store := FileStore{
		Logger:     logger,
		tempSuffix: ".tmp~",
	}

	return &store, nil
}

// GetFile returns the file info by index.
func (store *FileStore) GetFile(index FileIndex) (File, error) {
	logger := logwrapper.FuncLogger(store.Logger)
	defer logwrapper.TraceFunc(logger)()

	if index < 0 || index >= FileIndex(len(store.files)) {
		return File{}, ErrIndexDoesNotExist
	}

	store.mutex.RLock()
	file := store.files[index]
	store.mutex.RUnlock()

	return file, nil
}

// AddFile adds a new file to the store and checks if it is possible to access the file for
// read and write actions. If the file does not exist, a new empty file is created.
func (store *FileStore) AddFile(path string) (index FileIndex, err error) {
	logger := logwrapper.FuncLogger(store.Logger)
	defer logwrapper.TraceFunc(logger)()

	store.mutex.Lock()
	index = FileIndex(len(store.files))
	newFile := File{
		Index:    index,
		Filepath: path,
	}

	store.files = append(store.files, newFile)
	store.mutex.Unlock()

	err = store.checkFileAccess(index)

	return index, err
}

func (store *FileStore) checkFileAccess(index FileIndex) error {
	logger := logwrapper.FuncLogger(store.Logger)
	defer logwrapper.TraceFunc(logger)()

	file, err := store.GetFile(index)
	if err != nil {
		return err
	}

	handle := store.Open(index)

	if info, infoErr := os.Stat(file.Filepath); infoErr != nil {
		if !os.IsNotExist(infoErr) {
			logger.Error().Msgf("Cannot access file %v: %v", file.Filepath, infoErr)
			return fmt.Errorf("cannot access file: %w", infoErr)
		}

		if err = os.MkdirAll(filepath.Dir(file.Filepath), folderPermissions); err != nil {
			logger.Error().Msgf("Cannot create directory for file %v: %v", file.Filepath, err)
			return fmt.Errorf("cannot create directory: %w", err)
		}

		handle.Reader()
		handle.Writer()

		if handle.Err != nil {
			logger.Error().Msgf("Cannot create file %v: %v", file.Filepath, handle.Err)
			return fmt.Errorf("cannot create file: %w", handle.Err)
		}
	} else {
		content := make([]byte, info.Size())
		if _, err = handle.Reader().Read(content); err != nil {
			if handle.Err != nil {
				logger.Error().Msgf("Cannot open file %v: %v", file.Filepath, err)
				return fmt.Errorf("cannot open file: %w", handle.Err)
			}
			logger.Error().Msgf("Cannot read file %v: %v", file.Filepath, err)
			return fmt.Errorf("cannot read file: %w", err)
		}

		if _, err = handle.Writer().Write(content); err != nil {
			if handle.Err != nil {
				logger.Error().Msgf("Cannot open file %v: %v", file.Filepath, handle.Err)
				return fmt.Errorf("cannot open file: %w", handle.Err)
			}
			logger.Error().Msgf("Cannot write file %v: %v", file.Filepath, err)
			return fmt.Errorf("cannot write file: %w", err)
		}
	}

	err = handle.SaveAndClose()

	return err
}

// AddFileWithContent adds a new file to the store and checks if it is possible to access the file for
// read and write actions. If the file is empty or does not exist, the content is added.
func (store *FileStore) AddFileWithContent(path string, content string) (index FileIndex, err error) {
	logger := logwrapper.FuncLogger(store.Logger)
	defer logwrapper.TraceFunc(logger)()

	index, err = store.AddFile(path)
	if err != nil {
		return index, err
	}

	file, err := store.GetFile(index)
	if err != nil {
		return index, err
	}

	// NOTE: if file is empty (or newly created) we add content
	if info, infoErr := os.Stat(file.Filepath); infoErr != nil {
		return index, fmt.Errorf("failed getting file info: %w", infoErr)
	} else if info.Size() == 0 {
		handle := store.Open(index)
		if _, err = handle.Writer().WriteString(content); err != nil || handle.Err != nil {
			return index, fmt.Errorf("could not write content: %w", err)
		}

		if err = handle.SaveAndClose(); err != nil {
			return index, err
		}
	}

	return index, err
}

// Delete removes the file from the filesystem.
func (store *FileStore) Delete(index FileIndex) error {
	logger := logwrapper.FuncLogger(store.Logger)
	defer logwrapper.TraceFunc(logger)()

	file, err := store.GetFile(index)
	if err != nil {
		return err
	}

	err = os.Remove(file.Filepath)

	return fmt.Errorf("failed to remove file: %w", err)
}

// Open returns an intermediate file handle. This must be used in combination with the Reader or Writer function to
// get the actual file handle. It is used to track the read or write file handles.
func (store *FileStore) Open(index FileIndex) (file OpenFile) {
	file.index = index
	file.store = store

	return file
}

// Reader returns the read file handle. If the handle already exists, the existing handle is returned.
// Errors can be checked via the Err variable in the openFile object.
func (oFile *OpenFile) Reader() *os.File {
	logger := logwrapper.FuncLogger(oFile.store.Logger)
	defer logwrapper.TraceFunc(logger)()

	if oFile.readHandle != nil {
		return oFile.readHandle
	}

	file, err := oFile.store.GetFile(oFile.index)
	if err != nil {
		logger.Error().Msgf("File with index %d not found in store: %v", oFile.index, err)
		oFile.Err = err

		return nil
	}

	if oFile.readHandle, err = os.OpenFile(file.Filepath, os.O_RDONLY|os.O_CREATE, filePermissions); err != nil {
		logger.Error().Msgf("Failed to open file %v: %v", file.Filepath, err)
		oFile.Err = err
	}

	return oFile.readHandle
}

// Writer returns the write file handle (to a temporary file). If the handle already exists, the existing handle is returned.
// Errors can be checked via the Err variable in the openFile object.
func (oFile *OpenFile) Writer() *os.File {
	logger := logwrapper.FuncLogger(oFile.store.Logger)
	defer logwrapper.TraceFunc(logger)()

	if oFile.writeHandle != nil {
		return oFile.writeHandle
	}

	file, err := oFile.store.GetFile(oFile.index)
	if err != nil {
		logger.Error().Msgf("File with index %d not found in store: %v", oFile.index, err)
		oFile.Err = err

		return nil
	}

	swapFilename := filepath.Clean(file.Filepath + oFile.store.tempSuffix)
	if oFile.writeHandle, err = os.OpenFile(swapFilename, os.O_WRONLY|os.O_CREATE, filePermissions); err != nil {
		logger.Error().Msgf("Failed to open file %v: %v", swapFilename, err)
		oFile.Err = err

		return oFile.writeHandle
	}

	return oFile.writeHandle
}

// SaveAndClose closes the open read and/or write handle. If the write handle was opened,
// the file is stored on disk atomically.
func (oFile *OpenFile) SaveAndClose() error {
	logger := logwrapper.FuncLogger(oFile.store.Logger)
	defer logwrapper.TraceFunc(logger)()

	file, err := oFile.store.GetFile(oFile.index)
	if err != nil {
		return err
	}

	if oFile.readHandle != nil {
		if err := oFile.readHandle.Close(); err != nil {
			logger.Error().Msgf("Cannot close file %v: %v", file.Filepath, err)
			return fmt.Errorf("cannot close file: %w", err)
		}

		oFile.readHandle = nil
	}

	if oFile.writeHandle != nil {
		if err := oFile.writeHandle.Close(); err != nil {
			logger.Error().Msgf("Cannot close file %v: %v", file.Filepath, err)
			return fmt.Errorf("cannot write file: %w", err)
		}

		oFile.writeHandle = nil

		swapFilename := filepath.Clean(file.Filepath + oFile.store.tempSuffix)
		if err := os.Rename(swapFilename, file.Filepath); err != nil {
			logger.Error().Msgf("Cannot save file %v: %v", file.Filepath, err)
			return fmt.Errorf("cannot save file: %w", err)
		}
	}

	return nil
}
