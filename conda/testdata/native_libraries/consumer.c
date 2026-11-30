#define _GNU_SOURCE
#include <dlfcn.h>
#include <stdio.h>
extern int rcc313_value(void);
int main(void) {
    Dl_info direct, transitive;
    if (!dladdr((void *)rcc313_value, &direct) ||
        !dladdr(dlsym(RTLD_DEFAULT, "rcc313_dependency"), &transitive)) return 2;
    printf("%d\n%s\n%s\n", rcc313_value(), direct.dli_fname, transitive.dli_fname);
    return rcc313_value() != 313;
}
