package api

import (
 "bytes"
 "net/http"
 "net/http/httptest"
 "strings"
 "testing"

 "github.com/atenamir/update-toolbox-v2/internal/application"
)

func TestNewHandlerRequiresToken(t *testing.T){
 if _,err:=NewHandler(application.Service{},"");err==nil{
  t.Fatal("expected missing API token to be rejected")
 }
}

func TestReadOnlyAPIRequiresAuthAndRejectsBadJSON(t *testing.T){
 handler,err:=NewHandler(application.Service{},"a-test-token-with-sufficient-length")
 if err!=nil{t.Fatal(err)}
 req:=httptest.NewRequest(http.MethodGet,"/v1/health",nil)
 res:=httptest.NewRecorder()
 handler.ServeHTTP(res,req)
 if res.Code!=http.StatusUnauthorized{t.Fatalf("expected 401, got %d",res.Code)}
 req=httptest.NewRequest(http.MethodGet,"/v1/health",nil)
 req.Header.Set("Authorization","Bearer a-test-token-with-sufficient-length")
 res=httptest.NewRecorder()
 handler.ServeHTTP(res,req)
 if res.Code!=http.StatusOK{t.Fatalf("expected 200, got %d",res.Code)}

 req=httptest.NewRequest(http.MethodPost,"/v1/preflight",bytes.NewBufferString(`{"unknown":1}`))
 req.Header.Set("Authorization","Bearer a-test-token-with-sufficient-length")
 res=httptest.NewRecorder()
 handler.ServeHTTP(res,req)
 if res.Code!=http.StatusBadRequest{t.Fatalf("expected invalid body 400, got %d: %s",res.Code,res.Body.String())}
}

func TestAPIIsReadOnly(t *testing.T) {
 handler,err:=NewHandler(application.Service{},"a-test-token-with-sufficient-length")
 if err!=nil{t.Fatal(err)}
 req:=httptest.NewRequest(http.MethodPost,"/v1/apply",strings.NewReader("{}"))
 req.Header.Set("Authorization","Bearer a-test-token-with-sufficient-length")
 res:=httptest.NewRecorder()
 handler.ServeHTTP(res,req)
 if res.Code!=http.StatusNotFound{t.Fatalf("apply should not be exposed: got %d",res.Code)}
}
