package patch

import (
 "crypto/sha256"
 "encoding/hex"
 "encoding/json"
 "fmt"
 "io"
 "os"
 "path/filepath"
)

// BackupIntegrityIndex checks the patch-level backup at rest.
// Hashes detect accidental corruption; they do not authenticate an attacker
// able to rewrite both the backup and its index. Service/DB backups come later.
type BackupIntegrityIndex struct {
 FormatVersion int `json:"format_version"`
 ManifestSHA256 string `json:"manifest_sha256"`
 Files []BackupIntegrityFile `json:"files"`
}
type BackupIntegrityFile struct {
 Path string `json:"path"`
 SHA256 string `json:"sha256"`
 Size int64 `json:"size"`
}

func backupFileDigest(root *os.Root, name string) (string,int64,error) {
 info,err:=root.Lstat(name)
 if err!=nil{return "",0,err}
 if !info.Mode().IsRegular(){return "",0,fmt.Errorf("%q must be a regular file",name)}
 f,err:=root.Open(name)
 if err!=nil{return "",0,err}
 defer f.Close()
 opened,err:=f.Stat()
 if err!=nil{return "",0,err}
 if !opened.Mode().IsRegular(){return "",0,fmt.Errorf("%q is not a regular opened file",name)}
 h:=sha256.New()
 size,err:=io.Copy(h,f)
 if err!=nil{return "",0,err}
 return hex.EncodeToString(h.Sum(nil)),size,nil
}

func makeBackupIntegrityIndex(dir string, manifest PatchManifest) error {
 root,err:=os.OpenRoot(dir)
 if err!=nil{return err}
 defer root.Close()
 digest,_,err:=backupFileDigest(root,"manifest.json")
 if err!=nil{return fmt.Errorf("hash backup manifest: %w",err)}
 index:=BackupIntegrityIndex{FormatVersion:1,ManifestSHA256:digest,Files:make([]BackupIntegrityFile,0)}
 for _,item:=range manifest.Files {
  if item.Status!="M" && item.Status!="D"{continue}
  relative,err:=filepath.Localize(item.Path)
  if err!=nil{return err}
  hash,size,err:=backupFileDigest(root,filepath.Join("files",relative))
  if err!=nil{return fmt.Errorf("hash backup %q: %w",item.Path,err)}
  index.Files=append(index.Files,BackupIntegrityFile{Path:item.Path,SHA256:hash,Size:size})
 }
 data,err:=json.MarshalIndent(index,"","  ")
 if err!=nil{return err}
 f,err:=root.OpenFile("integrity.json",os.O_CREATE|os.O_EXCL|os.O_WRONLY,0600)
 if err!=nil{return err}
 _,writeErr:=f.Write(append(data,'\n'))
 if writeErr==nil{writeErr=f.Sync()}
 closeErr:=f.Close()
 if writeErr!=nil{return writeErr}
 return closeErr
}

// VerifyBackupIntegrity rejects missing, tampered, or symlinked backup artifacts.
// No installation files or databases are changed.
func VerifyBackupIntegrity(dir string) error {
 if dir=="" || !filepath.IsAbs(dir){return fmt.Errorf("backup directory must be absolute")}
 info,err:=os.Lstat(dir)
 if err!=nil{return fmt.Errorf("inspect backup directory: %w",err)}
 if !info.IsDir() || info.Mode()&os.ModeSymlink!=0{return fmt.Errorf("backup directory must be a real directory")}
 root,err:=os.OpenRoot(dir)
 if err!=nil{return err}
 defer root.Close()
 indexData,err:=root.ReadFile("integrity.json")
 if err!=nil{return fmt.Errorf("read backup integrity index: %w",err)}
 var index BackupIntegrityIndex
 if err:=json.Unmarshal(indexData,&index);err!=nil{return fmt.Errorf("decode backup index: %w",err)}
 if index.FormatVersion!=1{return fmt.Errorf("unsupported backup integrity format %d",index.FormatVersion)}
 manifestData,err:=root.ReadFile("manifest.json")
 if err!=nil{return fmt.Errorf("read backup manifest: %w",err)}
 manifestHash,_,err:=backupFileDigest(root,"manifest.json")
 if err!=nil{return err}
 if index.ManifestSHA256!=manifestHash{return fmt.Errorf("backup manifest integrity mismatch")}
 var manifest PatchManifest
 if err:=json.Unmarshal(manifestData,&manifest);err!=nil{return fmt.Errorf("decode backup manifest: %w",err)}
 if err:=ValidatePatchManifest(manifest);err!=nil{return fmt.Errorf("validate backup manifest: %w",err)}
 expected:=make(map[string]bool)
 for _,file:=range manifest.Files {
  if file.Status=="M" || file.Status=="D"{expected[file.Path]=true}
 }
 if len(index.Files)!=len(expected){return fmt.Errorf("backup index file count mismatch")}
 seen:=make(map[string]bool)
 for _,entry:=range index.Files{
  if !expected[entry.Path] || seen[entry.Path]{return fmt.Errorf("unexpected or repeated backup index path %q",entry.Path)}
  seen[entry.Path]=true
  rel,err:=filepath.Localize(entry.Path)
  if err!=nil{return err}
  digest,size,err:=backupFileDigest(root,filepath.Join("files",rel))
  if err!=nil{return fmt.Errorf("inspect backup %q: %w",entry.Path,err)}
  if digest!=entry.SHA256 || size!=entry.Size {
   return fmt.Errorf("backup integrity mismatch for %q",entry.Path)
  }
 }
 return nil
}
