// Package dbbackup provides a guarded MariaDB dump primitive for disposable
// integration labs. It does not expose a customer-facing backup command yet.
package dbbackup

import (
 "context"
 "crypto/sha256"
 "encoding/hex"
 "encoding/json"
 "errors"
 "fmt"
 "io"
 "os"
 "os/exec"
 "path/filepath"
 "regexp"
 "runtime"
 "strings"
)

var namePattern=regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_-]*$`)
var databasePattern=regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_$-]*$`)

// Request is supplied by the approved service inventory, not by an update archive.
// Password must never be logged or sent in CLI arguments.
type Request struct {
 ComposeFile string
 DatabaseService string
 Host string
 Port string
 Database string
 Username string
 Password string
}

// Result is meaningful only after an exit-code-zero, nonempty dump and durable
// integrity metadata have been written.
type Result struct {
 Directory string `json:"directory"`
 SQLPath string `json:"sql_path"`
 SHA256 string `json:"sha256"`
 Size int64 `json:"size"`
}

type dumpMetadata struct {
 FormatVersion int `json:"format_version"`
 SHA256 string `json:"sha256"`
 Size int64 `json:"size"`
}

func (r Request) validate() error {
 if runtime.GOOS!="linux" {return errors.New("MariaDB backup lab currently requires Linux")}
 if r.ComposeFile=="" || !filepath.IsAbs(r.ComposeFile) {return errors.New("compose file must be an absolute path")}
 st,err:=os.Lstat(r.ComposeFile)
 if err!=nil{return fmt.Errorf("inspect compose file: %w",err)}
 if !st.Mode().IsRegular(){return errors.New("compose file must be a regular file")}
 if !namePattern.MatchString(r.DatabaseService){return errors.New("invalid database service name")}
 if r.Host=="" || strings.ContainsAny(r.Host," \t\r\n\x00") || strings.HasPrefix(r.Host,"-"){return errors.New("invalid database host")}
 if !regexp.MustCompile(`^[0-9]{1,5}$`).MatchString(r.Port){return errors.New("database port must be numeric")}
 if !databasePattern.MatchString(r.Database){return errors.New("invalid database name")}
 if !databasePattern.MatchString(r.Username){return errors.New("invalid database username")}
 if r.Password=="" || strings.ContainsRune(r.Password,0){return errors.New("database password is missing or invalid")}
 return nil
}

// Dump runs Docker Compose with a MariaDB client inside an ephemeral container.
// The client sees MYSQL_PWD through inherited environment, never command args.
// Warning: MYSQL_PWD still exists in the process/container environment and is
// visible to sufficiently privileged local/Docker users.
func Dump(ctx context.Context,r Request) (Result,error){
 var zero Result
 if ctx==nil{return zero,errors.New("context is required")}
 if err:=ctx.Err();err!=nil{return zero,err}
 if err:=r.validate();err!=nil{return zero,err}
 root:=os.TempDir()
 if runtime.GOOS=="linux"{root="/tmp"}
 directory,err:=os.MkdirTemp(root,"toolbox-dbbackup-*")
 if err!=nil{return zero,fmt.Errorf("create backup workspace: %w",err)}
 complete:=false
 defer func(){if !complete{_ = os.RemoveAll(directory)}}()
 sqlPath:=filepath.Join(directory,"database.sql")
 output,err:=os.OpenFile(sqlPath,os.O_CREATE|os.O_EXCL|os.O_WRONLY,0600)
 if err!=nil{return zero,fmt.Errorf("create SQL output: %w",err)}
 h:=sha256.New()
 writer:=io.MultiWriter(output,h)
 args:=[]string{
  "compose","-f",r.ComposeFile,"run","--rm","-T","-e","MYSQL_PWD",
  r.DatabaseService,"mariadb-dump",
  "--single-transaction","--quick",
  "--user="+r.Username,"--host="+r.Host,"--port="+r.Port,
  "--",r.Database,
 }
 cmd:=exec.CommandContext(ctx,"docker",args...)
 cmd.Env=append(os.Environ(),"MYSQL_PWD="+r.Password)
 cmd.Stdout=writer
 // Bound stderr. Do not retain arbitrary driver output or dump contents.
 var stderr limitedStderr
 cmd.Stderr=&stderr
 runErr:=cmd.Run()
 syncErr:=output.Sync()
 closeErr:=output.Close()
 if runErr!=nil{
  message:=strings.ReplaceAll(stderr.String(),r.Password,"[REDACTED]")
  if len(message)>300 {message=message[:300]}
  if message=="" {return zero,fmt.Errorf("database dump command failed: %w",runErr)}
  return zero,fmt.Errorf("database dump command failed: %w (%s)",runErr,message)
 }
 if syncErr!=nil{return zero,fmt.Errorf("sync SQL dump: %w",syncErr)}
 if closeErr!=nil{return zero,fmt.Errorf("close SQL dump: %w",closeErr)}
 st,err:=os.Stat(sqlPath)
 if err!=nil{return zero,err}
 if st.Size()==0{return zero,errors.New("database dump was empty")}
 digest:=hex.EncodeToString(h.Sum(nil))
 metadata:=dumpMetadata{FormatVersion:1,SHA256:digest,Size:st.Size()}
 data,err:=json.MarshalIndent(metadata,"","  ")
 if err!=nil{return zero,err}
 meta,err:=os.OpenFile(filepath.Join(directory,"integrity.json"),os.O_CREATE|os.O_EXCL|os.O_WRONLY,0600)
 if err!=nil{return zero,err}
 _,writeErr:=meta.Write(append(data,'\n'))
 if writeErr==nil{writeErr=meta.Sync()}
 metaCloseErr:=meta.Close()
 if writeErr!=nil{return zero,writeErr}
 if metaCloseErr!=nil{return zero,metaCloseErr}
 if err:=Verify(directory);err!=nil{return zero,fmt.Errorf("verify new database dump: %w",err)}
 complete=true
 return Result{Directory:directory,SQLPath:sqlPath,SHA256:digest,Size:st.Size()},nil
}

// limitedStderr prevents external commands from exhausting memory.
type limitedStderr struct { data []byte }
func (b *limitedStderr) Write(p []byte)(int,error){
 const limit=4096
 remaining:=limit-len(b.data)
 if remaining>0 {
  if len(p)<remaining {remaining=len(p)}
  b.data=append(b.data,p[:remaining]...)
 }
 return len(p),nil
}
func (b *limitedStderr) String()string{return string(b.data)}

// Verify detects corruption of a completed dump at rest; it is not proof of
// SQL restorability or authenticity against an attacker able to rewrite both files.
func Verify(dir string)error{
 if dir=="" || !filepath.IsAbs(dir){return errors.New("dump directory must be absolute")}
 info,err:=os.Lstat(dir)
 if err!=nil{return err}
 if !info.IsDir() || info.Mode()&os.ModeSymlink!=0{return errors.New("dump directory must be a real directory")}
 root,err:=os.OpenRoot(dir)
 if err!=nil{return err}
 defer root.Close()
 data,err:=root.ReadFile("integrity.json")
 if err!=nil{return err}
 var meta dumpMetadata
 if err:=json.Unmarshal(data,&meta);err!=nil{return err}
 if meta.FormatVersion!=1 || meta.Size<=0 || len(meta.SHA256)!=64{return errors.New("invalid SQL dump integrity metadata")}
 info,err=root.Lstat("database.sql")
 if err!=nil{return err}
 if !info.Mode().IsRegular(){return errors.New("SQL dump is not a regular file")}
 f,err:=root.Open("database.sql")
 if err!=nil{return err}
 defer f.Close()
 opened,err:=f.Stat()
 if err!=nil{return err}
 if !opened.Mode().IsRegular(){return errors.New("opened SQL dump is not regular")}
 hash:=sha256.New()
 n,err:=io.Copy(hash,f)
 if err!=nil{return err}
 if n!=meta.Size || hex.EncodeToString(hash.Sum(nil))!=meta.SHA256 {
  return errors.New("SQL dump integrity mismatch")
 }
 return nil
}
