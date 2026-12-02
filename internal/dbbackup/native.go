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
 "runtime"
 "strings"
)

// NativeRequest uses local MariaDB Unix socket authentication. It deliberately
// never accepts a password or remote host, and has no customer-facing endpoint.
// Run as an OS user authorised to connect to the disposable test database.
type NativeRequest struct {
 Database string
 Username string
}

// NativeDump invokes the locally installed mariadb-dump binary, rather than
// Docker. This is a Linux laboratory adapter, not a production backup workflow.
func NativeDump(ctx context.Context, r NativeRequest) (Result,error) {
 var zero Result
 if ctx==nil{return zero,errors.New("context is required")}
 if err:=ctx.Err();err!=nil{return zero,err}
 if runtime.GOOS!="linux"{return zero,errors.New("native MariaDB dump requires Linux")}
 if !databasePattern.MatchString(r.Database){return zero,errors.New("invalid database name")}
 if !databasePattern.MatchString(r.Username){return zero,errors.New("invalid database username")}

 directory,err:=os.MkdirTemp("/tmp","toolbox-native-dbbackup-*")
 if err!=nil{return zero,fmt.Errorf("create native dump directory: %w",err)}
 complete:=false
 defer func(){if !complete{_ = os.RemoveAll(directory)}}()
 outputPath:=filepath.Join(directory,"database.sql")
 output,err:=os.OpenFile(outputPath,os.O_CREATE|os.O_EXCL|os.O_WRONLY,0600)
 if err!=nil{return zero,fmt.Errorf("create SQL output: %w",err)}
 hash:=sha256.New()
 args:=[]string{
  "--protocol=socket",
  "--single-transaction","--quick",
  "--user="+r.Username,
  "--",r.Database,
 }
 cmd:=exec.CommandContext(ctx,"mariadb-dump",args...)
 // Explicitly disable using a remotely supplied DB password. The MariaDB
 // client may still read *local* option files; lab operators control those.
 cmd.Env=filteredNativeEnv(os.Environ())
 cmd.Stdout=io.MultiWriter(output,hash)
 var stderr limitedStderr
 cmd.Stderr=&stderr
 runErr:=cmd.Run()
 syncErr:=output.Sync()
 closeErr:=output.Close()
 if runErr!=nil{
  msg:=strings.TrimSpace(stderr.String())
  if len(msg)>300{msg=msg[:300]}
  if msg==""{return zero,fmt.Errorf("native mariadb-dump failed: %w",runErr)}
  return zero,fmt.Errorf("native mariadb-dump failed: %w (%s)",runErr,msg)
 }
 if syncErr!=nil{return zero,fmt.Errorf("sync SQL dump: %w",syncErr)}
 if closeErr!=nil{return zero,fmt.Errorf("close SQL dump: %w",closeErr)}
 st,err:=os.Stat(outputPath)
 if err!=nil{return zero,err}
 if st.Size()==0{return zero,errors.New("native database dump was empty")}
 digest:=hex.EncodeToString(hash.Sum(nil))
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
 if err:=Verify(directory);err!=nil{return zero,fmt.Errorf("verify native dump: %w",err)}
 complete=true
 return Result{Directory:directory,SQLPath:outputPath,SHA256:digest,Size:st.Size()},nil
}

// Strip inherited credential environment variables so that the local socket
// authentication choice cannot silently become a password-based connection.
func filteredNativeEnv(env []string) []string {
 result:=make([]string,0,len(env))
 for _,entry:=range env {
  key,_,_:=strings.Cut(entry,"=")
  switch strings.ToUpper(key) {
  case "MYSQL_PWD","MARIADB_PWD","MYSQL_HOST","MYSQL_TCP_PORT","MYSQL_UNIX_PORT":
   continue
  }
  result=append(result,entry)
 }
 return result
}
