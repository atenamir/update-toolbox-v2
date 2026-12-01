package patch

import (
 "os"
 "path/filepath"
 "strings"
 "testing"
)

func integrityTestBackup(t *testing.T) string {
 t.Helper()
 installed:=t.TempDir()
 if err:=os.WriteFile(filepath.Join(installed,"old.txt"),[]byte("original"),0600);err!=nil{t.Fatal(err)}
 manifest:=PatchManifest{
  FromVersion:"v1.0.0",ToVersion:"v1.1.0",
  Files:[]PatchFile{
   {Path:"old.txt",Status:"M",SHA256:CalculateSHA256([]byte("changed"))},
   {Path:"new.txt",Status:"A",SHA256:CalculateSHA256([]byte("added"))},
  },
 }
 backup,err:=CreateBackup(manifest,installed)
 if err!=nil{t.Fatal(err)}
 t.Cleanup(func(){_ = os.RemoveAll(backup)})
 return backup
}

func TestBackupIntegrityRoundTrip(t *testing.T){
 backup:=integrityTestBackup(t)
 if err:=VerifyBackupIntegrity(backup);err!=nil{t.Fatal(err)}
 if _,err:=os.Stat(filepath.Join(backup,"integrity.json"));err!=nil{t.Fatal(err)}
}

func TestBackupIntegrityRejectsCorruptFile(t *testing.T){
 backup:=integrityTestBackup(t)
 path:=filepath.Join(backup,"files","old.txt")
 if err:=os.WriteFile(path,[]byte("tampered"),0600);err!=nil{t.Fatal(err)}
 if err:=VerifyBackupIntegrity(backup);err==nil || !strings.Contains(err.Error(),"integrity mismatch"){
  t.Fatalf("expected backup corruption rejection, got %v",err)
 }
}

func TestBackupIntegrityRejectsManifestTampering(t *testing.T){
 backup:=integrityTestBackup(t)
 path:=filepath.Join(backup,"manifest.json")
 if err:=os.WriteFile(path,[]byte("{}"),0600);err!=nil{t.Fatal(err)}
 if err:=VerifyBackupIntegrity(backup);err==nil{t.Fatal("expected changed manifest to fail")}
}

func TestBackupIntegrityRejectsMissingIndex(t *testing.T){
 backup:=integrityTestBackup(t)
 if err:=os.Remove(filepath.Join(backup,"integrity.json"));err!=nil{t.Fatal(err)}
 if err:=VerifyBackupIntegrity(backup);err==nil{t.Fatal("expected missing index to fail")}
}

func TestBackupIntegrityRejectsSymlinkedFile(t *testing.T){
 backup:=integrityTestBackup(t)
 original:=filepath.Join(backup,"files","old.txt")
 if err:=os.Remove(original);err!=nil{t.Fatal(err)}
 if err:=os.Symlink(filepath.Join(backup,"manifest.json"),original);err!=nil{
  t.Skipf("symlink not available: %v",err)
 }
 if err:=VerifyBackupIntegrity(backup);err==nil{t.Fatal("expected symlink to fail")}
}
